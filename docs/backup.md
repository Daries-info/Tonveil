# Backup and restore

Tonveil backs up its database and, as far as you choose, the audio files to a folder or to an SFTP server. It can run on a schedule. A snapshot is brought back with a command on the server.

- [Set up](#set-up)
- [Folder targets](#folder-targets)
- [SFTP targets](#sftp-targets)
- [What is saved](#what-is-saved)
- [Encryption and the emergency key](#encryption-and-the-emergency-key)
- [Schedule and running by hand](#schedule-and-running-by-hand)
- [Restoring](#restoring)

The examples use the [command line tool](cli.md); everything is also available through the [API](api/backup.md). Only admins may configure backups.

## Set up

A daily backup at half past three into the backup folder:

```sh
tonveil backup set --schedule daily --time 03:30 --timezone Europe/Berlin
```

The first time, you are asked for a passphrase (at least 10 characters), and the **emergency key** is shown, this one time:

```
EMERGENCY KEY, shown only this once. It opens the backup if the passphrase is lost. Keep it safe, away from the server:

  AGE-SECRET-KEY-1…
```

Write it down or put it into a password manager. Then try the backup:

```console
$ tonveil backup run --wait
Backup finished: ok 20261226T101917Z
$ tonveil backup snapshots
NAME              CREATED_AT            FILES  ENCRYPTED  DAMAGED
20261226T101917Z  2026-12-26T10:19:17Z  3      true       false
```

`tonveil backup show` tells the settings, the last run, its warnings and the next run.

## Folder targets

A folder target is a directory below the backup directory: `BACKUP_ROOT` in `.env` (default `./backup`), which the server sees as `/backup`. Mount a second disk, a USB disk or a network share **below** it, not on it. A copy on the same disk as the music does not survive a broken disk.

```sh
tonveil backup set --target folder --path nas
```

The server makes the folder `nas` itself. A directory you made or mounted there
must be writable for the user 10001.

`--path ""` is the backup directory itself. The target must not overlap a storage location or an import folder.

Tonveil writes a marker file into the target. If it is missing, for example because a share is not mounted, the run fails instead of writing into the empty mount point.

## SFTP targets

```sh
tonveil backup set --target sftp --host backup.example.com --port 22 --user radio --path tonveil
```

1. `tonveil` shows the fingerprint of the host key of the server and asks whether it is right. Compare it with the one of the server, there for example with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. Nothing is sent before you confirm.
2. You are asked for the password. Or use a key without a passphrase: `--key-file backup_key`.

`--path` is absolute, or relative to the directory the login starts in. A changed host key stops the backup until you confirm the new one with `--host-key`.

Scripts give both directly: `--host-key SHA256:… --password-file secret.txt`.

The login is stored in the database, is never shown and is **not part of any backup**: after a restore you enter it again.

## What is saved

The database is always saved: streams, titles with their data, categories, playlists, rotation plans, schedules, DJ accounts, API keys (as hashes), settings and the certificate with its private key.

| Part | Default | Change |
| --- | --- | --- |
| Audio files by type | all: `music,jingle,ad,other` | `--media jingle,ad` saves only these; `--media none` none |
| Audio files by storage location | all | `--locations Music,Jingles`; `--locations all` again |
| Listener statistics | saved | `--statistics=false` |
| What was on air | saved | `--play-log=false` |
| Change log | saved | `--audit-log=false` |

An example: music that exists elsewhere anyway is left out, jingles and ads are saved:

```sh
tonveil backup set --media jingle,ad,other
```

Audio files are copied once; later runs copy only new and changed ones. A file that cannot be read gives a warning; the snapshot is made without it.

## Encryption and the emergency key

Backups are encrypted by default with [age](https://age-encryption.org). The server can write backups without knowing the passphrase; opening one needs the passphrase or the emergency key.

**Without both, an encrypted backup is lost.** Nobody can recover it.

```sh
# change the passphrase (asks for the old one first)
tonveil backup set --change-passphrase

# passphrase forgotten: use the emergency key
tonveil backup set --change-passphrase --emergency-key-file key.txt

# both lost: start a new key pair; old snapshots stay readable with the old secrets only
tonveil backup set --new-key
```

`--encrypted=false` turns encryption off. Then anyone who can read the target can read the database, including the secret behind the listener pseudonyms.

The file `files.txt` of each snapshot is not encrypted: it lists IDs and checksums of audio files, so that the server can tidy up without the passphrase.

## Schedule and running by hand

```sh
tonveil backup set --schedule daily --time 03:30 --timezone Europe/Berlin
tonveil backup set --schedule weekly --weekday 7 --time 04:00     # Sundays
tonveil backup set --schedule off
tonveil backup set --keep 14
```

`keep` is the number of snapshots that stay (default 7). Older ones, and audio files nobody needs any more, are removed after the next successful run.

A time missed because the server was off is made up once. `tonveil backup run` works with every schedule. A failed run sends the event `backup.failed` and shows in `tonveil status`.

## Restoring

Restoring happens on the server with the server stopped. It brings back the database and then puts the audio files where the database expects them.

You need: the installation (see [installation](installation.md)), the backup target, and the passphrase or the emergency key.

### On a new machine

1. Install Tonveil as usual: compose file and `.env`, see [installation](installation.md). `.env` may have new passwords.
2. For a folder target, mount or copy the backup below `BACKUP_ROOT`. After copying run `sudo chown -R 10001:10001 backup`: a backup is closed to other users.
3. Do **not** start the server yet; go on below. The database starts by itself.

### Look and check

```sh
docker compose pull                    # on a new machine
docker compose stop app
docker compose run --rm app restore -list
docker compose run --rm app restore -verify
```

`-list` shows the snapshots. `restore` keeps a checked copy of the database dump in the container while it works, so the machine needs that much free space. `-verify` asks for the passphrase, decrypts and checks everything, and changes nothing. Do this now and then to know that your backup works.

### Restore

```console
$ docker compose stop app
$ docker compose run --rm app restore
Backup passphrase:
Snapshot 20261226T101917Z of 2026-12-26 10:19 UTC
Restoring the database ...
Restoring the audio files ...
Titles: 2 files kept, 1 restored, 0 missing
The previous database is kept as tonveil_before_20261226101917_00b3; remove it with: DROP DATABASE "tonveil_before_20261226101917_00b3";
Done. The backup schedule is off, and this server counts as a new installation: configure the backup with adopt to use the target again.
$ docker compose up -d
```

- The newest snapshot is taken; `-snapshot NAME` takes another one.
- If the database already holds streams, titles or keys, `-force` is needed. The previous database is kept under another name; remove it in `docker compose exec db psql -U tonveil -d postgres`.
- Audio files that are there and fit are kept. No file is overwritten.
- A title whose file is not in the backup is marked `missing`.
- If a storage location does not exist, you are asked before it is created; `-yes` answers yes.
- API keys, DJ passwords and the certificate are those of the snapshot.
- A snapshot of a newer version of Tonveil is refused: update first.
- A snapshot that is not encrypted is only used with `-unencrypted`, by `restore` and `-verify` alike. Nothing shows who made it: anyone who can write to the target could have put it there, with their own API keys and commands for the database in it. Without encryption, protect the target as well as the server itself.
- A snapshot whose folder name does not fit the time it was made is refused, so that an old one cannot be renamed to look like the newest.

What encryption does not do: it keeps others from reading a backup, but it is no signature. Whoever knows the public key of your backup, for example from an older copy of the database, can make a snapshot that `restore` accepts. The copy of the key on the target is taken over unchecked as well. Keep write access to the target limited to the server, and look at the date `restore` prints.

### Options

| Option | Meaning |
| --- | --- |
| `-from DIR` | Folder target, below the backup directory or absolute |
| `-from sftp://user@host[:port]/path` | SFTP target; `/~/path` is below the login directory |
| `-host-key FP` | Its fingerprint; asked for if left out |
| `-password-file FILE`, `-key-file FILE` | SFTP login; the password is asked for if left out |
| `-passphrase-file FILE`, `-emergency-key-file FILE` | To open an encrypted backup |
| `-list`, `-verify`, `-snapshot NAME`, `-force`, `-yes`, `-unencrypted` | see above |

Restoring from an SFTP server on an empty machine:

```sh
docker compose run --rm app restore -from sftp://radio@backup.example.com/~/tonveil
```

A file for `-passphrase-file` and the like has to be visible inside the container, for example `docker compose run --rm -v "$PWD/pass.txt:/pass.txt:ro" app restore -passphrase-file /pass.txt`. It must be readable for the user 10001.

### After a restore

The schedule is off, so that a trial restore never overwrites good snapshots. To go on using the same target:

```sh
tonveil backup set --adopt --schedule daily
```

For an SFTP target, add the login again (`--password-file` or `--key-file`).
