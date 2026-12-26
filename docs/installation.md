# Installation

## Requirements

- Linux. The containers use the network of the host, which only works on Linux.
- Docker Engine with the Compose plugin (`docker compose version`).
- `git`, and `openssl` to make secrets.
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

### 1. Get the program

```sh
git clone https://github.com/Daries-info/Tonveil.git
cd Tonveil
```

### 2. Write `.env`

```sh
cp .env.example .env
chmod 600 .env
```

Open `.env` and fill in at least:

| Variable | Value |
|---|---|
| `DB_PASSWORD` | a long random password, e.g. from `openssl rand -hex 24` |
| `ADMIN_API_KEY` | the first key of the API, at least 32 characters, e.g. from `openssl rand -hex 32` |
| `TONVEIL_LANG` | `en` or `de`: the language of messages and logs |

All variables are listed in [configuration.md](configuration.md#environment-variables).

`ADMIN_API_KEY` only works while there is no admin key in the database. The
first setup makes a real admin key, and from then on the value in `.env` is
useless.

### 3. Make the folders

```sh
mkdir -p media/music backup
sudo chown -R 10001:10001 media backup
```

- `media` (`MEDIA_ROOT`) holds the music. It must exist before the start, so
  that a typo does not create an empty library. Every storage location and
  import folder is a directory below it.
- `backup` (`BACKUP_ROOT`) is where backups to a folder go. You only need it
  for that.
- The server runs as user and group 10001 (`TONVEIL_UID`, `TONVEIL_GID`). That
  user must be able to write to both.

### 4. Start

```sh
docker compose up -d --build
```

The first start builds the program, which takes a few minutes, and creates the
database. Check that it runs:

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

Mount disks and network shares **below** `MEDIA_ROOT`, for example:

```
media/
  music/      a storage location on the local disk
  nas/        a mounted NAS share, another storage location
  incoming/   an import folder that others copy files into
```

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

## Update

Back up first ([backup.md](backup.md)). Then:

```sh
git pull
docker compose up -d --build
```

The database is brought up to date at the start. Going back to an older version
is not supported; restore a backup made with that version instead.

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
