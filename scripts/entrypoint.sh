#!/bin/sh
# Prepares the mounted directories and starts the server as an unprivileged
# user. It never changes anything that is already in them: only an empty
# directory the server cannot write to is handed over to its user.
set -u

# Started with a user of its own ("user:" in a compose file): nothing to do.
if [ "$(id -u)" != 0 ]; then
	exec server "$@"
fi

uid=${TONVEIL_UID:-10001}
gid=${TONVEIL_GID:-10001}
media=${MEDIA_DIR:-/media}
backup=${BACKUP_DIR:-/backup}

# say ENGLISH GERMAN prints a message in the language of the system.
say() {
	case ${TONVEIL_LANG:-en} in
	de*) echo "tonveil: $2" >&2 ;;
	*) echo "tonveil: $1" >&2 ;;
	esac
}

for id in "$uid" "$gid"; do
	case $id in
	'' | *[!0-9]*) valid=no ;;
	*) if [ "$id" -gt 0 ]; then valid=yes; else valid=no; fi ;;
	esac
	if [ "$valid" = no ]; then
		say "TONVEIL_UID and TONVEIL_GID must be numbers above 0, not \"$uid:$gid\"" \
			"TONVEIL_UID und TONVEIL_GID müssen Zahlen über 0 sein, nicht \"$uid:$gid\""
		exit 2
	fi
done

# Every look at a directory has a limit: a dead network share must not keep the
# server from starting.
limited() {
	timeout -s KILL 10 "$@"
}
as_user() {
	limited su-exec "$uid:$gid" "$@"
}
writable() {
	as_user test -w "$1" -a -x "$1"
}

# empty DIR is true only if the directory could be listed and holds nothing but
# lost+found. A directory that cannot be read does not count as empty.
empty() {
	list=$(limited ls -A "$1" 2>/dev/null) || return 1
	[ -z "$list" ] || [ "$list" = "lost+found" ]
}

# prepare DIR makes an empty directory belong to the user of the server.
prepare() {
	writable "$1" && return 0
	empty "$1" || return 1
	limited chown "$uid:$gid" "$1" 2>/dev/null || return 1
	writable "$1"
}

# A filled media directory need not be writable itself: the storage locations
# below it are, and the server reports those that are not.
if prepare "$media"; then
	if empty "$media"; then
		as_user mkdir "$media/music" 2>/dev/null ||
			say "cannot create $media/music" "$media/music lässt sich nicht anlegen"
	fi
elif ! limited ls -A "$media" >/dev/null 2>&1 || empty "$media"; then
	say "the music directory (MEDIA_ROOT) is not usable for user $uid. On the host: sudo chown $uid:$gid <MEDIA_ROOT>" \
		"der Musikordner (MEDIA_ROOT) ist für Benutzer $uid nicht nutzbar. Auf dem Host: sudo chown $uid:$gid <MEDIA_ROOT>"
fi

if ! prepare "$backup"; then
	say "the backup directory (BACKUP_ROOT) is not writable for user $uid; backups to a folder will fail. On the host: sudo chown $uid:$gid <BACKUP_ROOT>" \
		"der Backup-Ordner (BACKUP_ROOT) ist für Benutzer $uid nicht beschreibbar; Backups in einen Ordner schlagen fehl. Auf dem Host: sudo chown $uid:$gid <BACKUP_ROOT>"
fi

# A backup copied from another machine often belongs to root and is closed to
# everyone else.
limited find "$backup" -maxdepth 2 -type d -name tonveil-backup 2>/dev/null |
	while IFS= read -r found; do
		as_user test -r "$found" -a -x "$found" ||
			say "the backup in $found is not readable for user $uid. On the host: sudo chown -R $uid:$gid <BACKUP_ROOT>" \
				"das Backup in $found ist für Benutzer $uid nicht lesbar. Auf dem Host: sudo chown -R $uid:$gid <BACKUP_ROOT>"
	done

exec su-exec "$uid:$gid" server "$@"
