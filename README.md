# Tonveil

Tonveil is a radio streaming server for Linux that is run entirely through its
API. It is a server of its own: it does not use or imitate Icecast or
SHOUTcast. There is no web interface; you set it up with the `tonveil` command
line program or with any HTTP client.

## What it does

- **Many streams** on one server, each with its own ports, program and DJs.
- **Listeners** choose MP3, AAC or Opus at 128 to 320 kbit/s, over HTTP or
  HTTPS, with song titles.
- **DJs** send live audio over an encrypted WebSocket connection. A DJ takes
  over from the automatic program at the end of the running title.
- **AutoDJ** with a music library, categories, playlists, rotation levels,
  schedules, jingles and ads, crossfade and loudness normalisation.
- **Music** by upload or from import folders, on local disks or network shares.
- **API keys with roles**, optionally limited to single streams; every change is
  in an audit log.
- **Listener statistics** without stored IP addresses, with countries if you
  add a free GeoLite2 account.
- **Backup** of database and audio files to a folder or an SFTP server,
  encrypted, on a schedule, with a restore command.
- Messages in **English or German**.

## Quick start

You need Linux (x86-64) with Docker and the Compose plugin. The image is
downloaded; there is nothing to build.

```sh
mkdir tonveil && cd tonveil
curl -fsSLO https://github.com/Daries-info/Tonveil/releases/latest/download/docker-compose.yml
# Writes the two secrets, unless there is a .env already
[ -e .env ] || (umask 077; printf 'DB_PASSWORD=%s\nADMIN_API_KEY=%s\n' "$(openssl rand -hex 24)" "$(openssl rand -hex 32)" > .env)
docker compose up -d --wait

docker compose cp app:/usr/local/bin/tonveil .
./tonveil setup
```

The full steps are in [docs/installation.md](docs/installation.md).

## Documentation

| Page | Content |
|---|---|
| [Installation](docs/installation.md) | Requirements, step by step with Docker, folders and network shares, certificate, updates |
| [Getting started](docs/getting-started.md) | From the first key to the first sound |
| [Configuration](docs/configuration.md) | Every environment variable and every setting |
| [Command line](docs/cli.md) | Every `tonveil` command with an example |
| [API reference](docs/api/README.md) | Basics and every operation |
| [Backup](docs/backup.md) | Setting up, checking, restoring |
| [For DJs](docs/dj.md) | Sending live audio |
| [DJ protocol](docs/dj-protocol.md) | For programs that send audio |
| [Operations](docs/operations.md) | Listeners, statistics, GeoLite2, sizing, load test |
| [Troubleshooting](docs/troubleshooting.md) | When something does not work |

The machine readable description of the API is
[api/openapi.yaml](api/openapi.yaml); a running server serves it at
`/api/v1/openapi.yaml`.

## License

Tonveil is free to use, also commercially. It may not be sold, and it may only
be changed to propose a pull request, see [CONTRIBUTING.md](CONTRIBUTING.md). The
source code is public, but it is not open source, see the file LICENSE.

The image contains software of others under their own licenses, among them
ffmpeg (GPL). See [where their license texts and source code
are](docs/installation.md#licenses-and-source-code).
