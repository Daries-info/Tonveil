# Command line tool `tonveil`

`tonveil` sets up and configures a server through its [API](api/README.md). It runs on the server itself or on any other Linux machine that can reach the API port. There is no graphical interface.

Daily work with music, playlists and schedules is done through the API; `tonveil api` calls any operation of it.

## Getting it

The container image holds the program. Copy it out:

```sh
docker compose cp app:/usr/local/bin/tonveil .
```

It is a single static binary; copy it wherever you like, for example to `/usr/local/bin`.

## Logging in

```console
$ tonveil login
Server address [https://localhost:9443]:
The server at https://localhost:9443 presents the certificate 705b37c1…
Compare it with the server log. Is it right? [y/N] y
API key:
Logged in to https://localhost:9443 as admin (admin); stored in /home/you/.config/tonveil/cli.json
```

The address, the key and the fingerprint of the certificate are stored in a file only you can read. The fingerprint is asked about for self-signed certificates; compare it with

```sh
docker compose logs app | grep fingerprint_sha256
```

The key is only sent after the certificate was checked, and only to the server it was stored for. If the certificate changes, `tonveil` refuses until you log in again. `tonveil logout` removes the file.

Without a login, give the server per call with `--url` and `--fingerprint`, or set `TONVEIL_URL`, `TONVEIL_API_KEY` and `TONVEIL_FINGERPRINT` (handy for scripts). `--key-file FILE` of `login` reads the key from a file, `-` from standard input.

## Options

They may stand before or after the command.

| Option | Meaning |
| --- | --- |
| `--url URL` | Server, e.g. `https://radio.example:9443` |
| `--fingerprint HEX` | SHA-256 of its certificate, for self-signed ones |
| `--config FILE` | Where `login` stores its data |
| `--json` | Answers as JSON, for scripts |
| `--lang en\|de` | Language |

Exit codes: `0` done, `1` failed, `2` wrong usage.

## Values, names and secrets

- Settings are given as `KEY=VALUE` with the field names of the API. Lists are written with commas, `none` means no value or an empty list. Quote values with spaces: `description="Music all day"`.
- Where a command asks for a stream, DJ, key, location or folder, give its **ID or its name** (user name for DJs; keys also by their prefix).
- **Secrets are never arguments**, because other users of the computer can see the process list. Passwords, passphrases and license keys are asked for, or read from a file with the `--…-file` options (`-` is standard input).
- Commands that delete something ask first; `--yes` answers for scripts.

## Overview

```console
$ tonveil status
Server https://localhost:9443: ok
Key admin (admin)

NAME      RUNNING  PROGRAM  DJ    LISTENERS  LISTENER_PORT  DJ_PORT  TITLE
My Radio  true     autodj   none  0          8001           8000     The Waves - Blue Hour

Backup: not configured
```

## setup

```sh
tonveil setup [--key-file FILE]
```

Leads through the first steps: admin key, storage location, first stream, first DJ. It can be run again; what exists is left as it is. See [getting started](getting-started.md#1-the-first-setup).

## settings

```sh
tonveil settings get
tonveil settings set max_listeners=2000 loudness_target_lufs=-16
```

All settings are listed in [configuration](configuration.md#settings).

## keys

```sh
tonveil keys list
tonveil keys create "studio desk" operator --streams "My Radio"
tonveil keys create "website" viewer --expires 2027-12-31T00:00:00Z
tonveil keys revoke "studio desk"
```

`create` takes a name and a role (`admin`, `manager`, `operator`, `viewer`). The key is shown this one time. `--streams` limits it to these streams, by name or ID, with commas. `--expires` takes an RFC 3339 time.

## streams

```sh
tonveil streams list
tonveil streams show "My Radio"
tonveil streams create "Night Radio" timezone=Europe/Berlin autodj_enabled=true
tonveil streams update "My Radio" crossfade_ms=2000 description="Music all day"
tonveil streams delete "Night Radio"
tonveil streams start "My Radio"
tonveil streams stop "My Radio"
tonveil streams restart "My Radio"
tonveil streams status "My Radio"
tonveil streams djs "My Radio"
tonveil streams allow "My Radio" anna
tonveil streams deny "My Radio" anna
```

`create` makes a stream but does not start it. `allow` and `deny` say which DJs may send to a stream. The fields are listed in [configuration](configuration.md#streams).

```console
$ tonveil streams status "My Radio"
dj.state           none
listeners          0
next.artist        North
next.title         Daylight
program            autodj
running            true
title              The Waves - Blue Hour
track.position_ms  17040
…
```

## djs

```sh
tonveil djs list
tonveil djs show anna
tonveil djs create anna display_name="Anna K."
tonveil djs update anna enabled=false
tonveil djs update anna --new-password
tonveil djs delete anna
```

`create` asks for the password (at least 10 characters), or reads it with `--password-file FILE`.

## locations

```sh
tonveil locations list
tonveil locations add Archive archive reserve_mb=2048
tonveil locations update Archive name="Old music"
tonveil locations check Archive
tonveil locations remove "Old music"
```

`add` takes a name and a directory **below the media directory**; it must exist and be empty. See [`createLocation`](api/storage.md#createlocation).

## import-folders

```sh
tonveil import-folders list
tonveil import-folders add Incoming incoming
tonveil import-folders add Spots spots type=ad
tonveil import-folders update Incoming category_ids=none
tonveil import-folders run
tonveil import-folders remove Spots
```

`category_ids` takes IDs of categories.

## tls

```sh
tonveil tls show
tonveil tls set --cert fullchain.pem --key privkey.pem
```

`set` installs a certificate and remembers its fingerprint for the next calls. Run it again after each renewal, for example from the hook of your ACME client.

## geoip

Optional, see [operations](operations.md#country-statistics-geolite2).

```sh
tonveil geoip show
tonveil geoip set 123456          # asks for the license key
tonveil geoip set 123456 --license-key-file license.txt
tonveil geoip update
tonveil geoip delete
```

## backup

```sh
tonveil backup show
tonveil backup set --schedule daily --time 03:30 --timezone Europe/Berlin
tonveil backup test
tonveil backup run --wait
tonveil backup snapshots
```

The guide is [backup](backup.md). Options of `backup set`:

| Option | Meaning |
| --- | --- |
| `--target folder\|sftp` | Where to |
| `--path DIR` | Folder below the backup directory, or directory on the SFTP server |
| `--host`, `--port`, `--user` | SFTP server |
| `--host-key FP` | Fingerprint of its host key, `SHA256:…`; asked for if left out |
| `--password-file FILE` | Password of the SFTP account |
| `--key-file FILE` | Private key instead of a password |
| `--ask-password` | Ask for the password again |
| `--media LIST` | Types whose audio is saved: `music,jingle,ad,other`, `all` or `none` |
| `--locations LIST` | Only audio of these storage locations; `all` for every one |
| `--statistics=BOOL`, `--play-log=BOOL`, `--audit-log=BOOL` | Leave parts of the database out |
| `--schedule off\|daily\|weekly` | When it runs by itself |
| `--time HH:MM`, `--weekday 1-7`, `--timezone ZONE` | Time of the schedule; 1 is Monday |
| `--keep N` | Snapshots to keep |
| `--encrypted=BOOL` | Encryption |
| `--passphrase-file FILE` | Read the passphrase instead of asking; also sets a new one |
| `--change-passphrase` | Ask for a new passphrase |
| `--old-passphrase-file FILE` | The current one, when changing |
| `--emergency-key-file FILE` | The emergency key, instead of the current passphrase |
| `--new-key` | Start a new key pair |
| `--adopt` | Take over a target another installation wrote to |

`backup test` takes the options of the target and changes nothing. `backup run --wait` waits for the end and fails if the backup failed, which is what a cron job wants.

## version

```sh
tonveil version
```

Says which version this copy of the program is; no server is needed. The version of the server: `docker compose exec app tonveil version`.

## api

Calls any operation of the API, with the path below `/api/v1`:

```sh
tonveil api GET /media?q=waves
tonveil api POST /categories --data '{"name": "Jingles"}'
tonveil api PATCH /media/$ID --data @title.json
tonveil api POST "/media?filename=song.flac" --upload song.flac
tonveil api PUT "/media/$ID/file?filename=better.flac" --upload better.flac
```

`--data` (or `-d`) takes JSON, `@FILE` or `-` for standard input. `--upload` sends a file as the body. Secrets must come from a file or standard input here as well.

Events (`GET /events`) are a WebSocket and cannot be read this way, see [events](api/events.md).
