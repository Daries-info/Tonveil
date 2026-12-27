# Installation

## Requirements

- Linux on x86-64. The containers use the network of the host, which only works
  on Linux.
- Docker Engine with the Compose plugin, version 2.26 or newer
  (`docker compose version`).
- `curl`, and `openssl` to make secrets.
- Disk space for your music, the database and, if you use it, backups.

How much CPU, memory and bandwidth you need depends on the number of listeners
and streams; see [sizing](operations.md#sizing-for-many-listeners).

### Ports

| Port | Used for | Open to |
|---|---|---|
| 9443/tcp (`API_PORT`) | API (HTTPS only) | whoever administers the server |
| 8000–8999/tcp | two per stream: listeners and DJs | listeners and DJs |
| 5432/tcp (`DB_PORT`) | PostgreSQL, bound to 127.0.0.1 | nobody from outside |

The ports must be free on the machine. If a PostgreSQL server already runs
there, choose another `DB_PORT`. The stream range can be changed later with the
settings `port_range_min` and `port_range_max`.

## Install

The program comes as a ready image, `ghcr.io/daries-info/tonveil`. You need one
file and two secrets.

### 1. Get the compose file

```sh
mkdir tonveil && cd tonveil
curl -fsSLO https://github.com/Daries-info/Tonveil/releases/latest/download/docker-compose.yml
```

### 2. Write `.env`

```sh
[ -e .env ] || (umask 077; printf 'DB_PASSWORD=%s\nADMIN_API_KEY=%s\n' "$(openssl rand -hex 24)" "$(openssl rand -hex 32)" > .env)
```

This does nothing if there is a `.env` already, so that your secrets are not
replaced.

| Variable | Value |
|---|---|
| `DB_PASSWORD` | a long random password, required |
| `ADMIN_API_KEY` | the first key of the API, at least 32 characters |
| `TONVEIL_LANG` | optional, `en` or `de`: the language of messages and logs |
| `TONVEIL_VERSION` | optional, the version of the image, see [versions](#versions) |

All variables are listed in [configuration.md](configuration.md#environment-variables);
[.env.example](../.env.example) holds them with comments.

`ADMIN_API_KEY` only works while there is no admin key in the database. The
first setup makes a real admin key, and from then on the value in `.env` is
useless.

### 3. Folders

Nothing to do for a standard installation. At the first start two folders appear
next to the compose file:

- `media` (`MEDIA_ROOT`) holds the music, with an empty folder `music` in it.
  Every storage location and import folder is a directory below `media`.
- `backup` (`BACKUP_ROOT`) is where backups to a folder go. You only need it for
  that.

The server runs as user and group 10001 (`TONVEIL_UID`, `TONVEIL_GID`). An
**empty** folder it cannot write to is handed over to that user. A folder with
content is never changed; if the server cannot use it, it says so in the log
together with the command to run.

A path in `MEDIA_ROOT` or `BACKUP_ROOT` that does not exist is created, so check
the spelling.

### 4. Start

```sh
docker compose up -d --wait
```

The first start downloads the images and creates the database. Check that it
runs:

```sh
curl -k https://localhost:9443/api/v1/health
# {"status":"ok"}
docker compose logs app
```

### 5. Note the certificate

A new server makes a certificate of its own. Its SHA-256 fingerprint is printed
when it is made and at every start:

```sh
docker compose logs app | grep fingerprint_sha256
```

`tonveil` and `djclient` ask you to confirm it, or take it with
`--fingerprint`. Compare it with this line. See
[Certificate](#certificate) for using your own.

### 6. Get the command line program

`tonveil` is part of the image. Copy it to the machine you work on:

```sh
docker compose cp app:/usr/local/bin/tonveil .
./tonveil setup
```

It is a single file without dependencies and also works on another Linux
computer with the same processor architecture: copy it there and give it the
address of the server. `setup` leads through the first steps; they are
described in [getting-started.md](getting-started.md).

`djclient`, the program that sends audio as a DJ, can be copied the same way
(`/usr/local/bin/djclient`). It needs `ffmpeg` on the machine where it runs.

## Music folders and network shares

Mount disks and network shares **below** `MEDIA_ROOT`, never on `MEDIA_ROOT`
itself, for example:

```
media/
  music/      a storage location on the local disk
  nas/        a mounted NAS share, another storage location
  incoming/   an import folder that others copy files into
```

The same holds for `BACKUP_ROOT`. A share mounted directly on one of the two
leaves an empty directory behind when it is not mounted, and a first setup would
then write to the system disk without noticing.

- Mounts made after the start of the containers become visible inside them.
- The user 10001 needs write access. For CIFS/SMB use the mount options
  `uid=10001,gid=10001`; for NFS set the ownership on the server or map the
  user.
- A share that is not mounted is noticed: every storage location holds a marker
  file, and without it nothing is written there.

Register the directories as described in
[getting-started.md](getting-started.md#2-storage-locations).

## Certificate

Listeners use HTTP or HTTPS on the same port. The API and DJs use TLS only.

To use a certificate of your own, for example from Let's Encrypt, give the chain
and the key to the server:

```sh
./tonveil tls set --cert fullchain.pem --key privkey.pem
```

It takes effect for new connections without a restart. Run the command again
after each renewal, for example from the deploy hook of your ACME client
(Tonveil does not request certificates itself; it does not use port 80 or 443,
so a standalone ACME client can use them).

A certificate of the server itself is renewed at a start when less than 30 days
remain. Its fingerprint then changes, and `tonveil login` has to confirm the
new one.

## Firewall

Open the stream ports to listeners and DJs, and the API port only to the places
you administer from. Example with `ufw`:

```sh
sudo ufw allow 8000:8999/tcp
sudo ufw allow from 203.0.113.10 to any port 9443 proto tcp
```

Do not put a reverse proxy in front of the listener ports: the server would see
the proxy instead of the listeners, which breaks countries, returning listeners
and the limits per address.

## Versions

`TONVEIL_VERSION` in `.env` selects the image: `latest` (the default) is the
newest one, `0.9` the newest 0.9.x, `0.9.0` exactly that one.

```sh
docker compose exec app tonveil version
```

## Licenses and source code

The image holds programs and libraries of others under their own licenses, among
them ffmpeg (GPL version 3). They are unchanged packages of Alpine Linux, except
libdvdcss: it is replaced by an empty library that decrypts nothing.

The license texts are in the image. `NOTICE` lists every package with its
version and license:

```sh
docker compose exec app cat /usr/share/licenses/alpine/NOTICE
docker compose cp app:/usr/share/licenses ./licenses
```

The source code of exactly these packages belongs to each version. Download
`tonveil-X.Y.Z-sources.tar` from the
[release](https://github.com/Daries-info/Tonveil/releases) of your version, or
take it from the registry:

```sh
docker create --name tonveil-sources ghcr.io/daries-info/tonveil:X.Y.Z-sources none
docker cp tonveil-sources:/tonveil-sources.tar .
docker rm tonveil-sources
```

It is about half a gigabyte. You do not need it to run Tonveil.

## Update

Back up first ([backup.md](backup.md)). Then:

```sh
curl -fsSLO https://github.com/Daries-info/Tonveil/releases/latest/download/docker-compose.yml
docker compose pull
docker compose up -d --wait
```

The first line brings changes of the compose file; keep your own additions in a
`docker-compose.override.yml`, which Compose reads on its own. The database is
brought up to date at the start. Going back to an older version is not
supported; restore a backup made with that version instead.

### The database role

The server logs into the database as `<DB_USER>_app`, a role that is no
superuser. The `db-setup` service of the compose file makes it before every
start of the server, and on the first update of an installation it also makes
it the owner of the database. Nothing has to be done by hand.

From then on the superuser `DB_USER` has no password: it only works inside the
database container.

```sh
docker compose exec db psql -U tonveil
```

Tools of your own that logged in as that user over the network stop working.
To go back to a compose file without `db-setup`, give the superuser its
password again first; the command asks for it, enter `DB_PASSWORD`:

```sh
docker compose exec db psql -U tonveil -d postgres -c '\password tonveil'
```

### From an installation built from the sources

Stay in the same directory, or set `MEDIA_ROOT` and `BACKUP_ROOT` to the full
paths of the existing folders: in another directory the defaults would create new
empty ones. Then replace `docker-compose.yml` and run the two Docker commands
above. The database, the music and the keys are kept. `TONVEIL_UID` must not be
0 any more.

## Lost the admin key

```sh
docker compose exec app server reset-admin
```

It prints a new admin key once.

## Remove

```sh
docker compose down        # stops; the database stays
docker compose down -v     # also deletes the database
```

The music in `MEDIA_ROOT` and backups in `BACKUP_ROOT` are never deleted by
this.
