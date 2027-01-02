# Getting started

From a fresh [installation](installation.md) to a radio station that plays. This takes a few minutes.

1. [The first setup](#1-the-first-setup)
2. [Storage locations](#2-storage-locations)
3. [Add music](#3-add-music)
4. [Listen](#4-listen)
5. [Jingles between the music](#5-jingles-between-the-music)
6. [Go on air as a DJ](#6-go-on-air-as-a-dj)
7. [What next](#7-what-next)

You need the `tonveil` program from [the installation](installation.md). Every step also shows the plain API call, if you prefer that.

## 1. The first setup

Have `ADMIN_API_KEY` from `.env` at hand and run:

```console
$ ./tonveil setup
Server address [https://localhost:9443]:
The server at https://localhost:9443 presents the certificate 705b37c17039822e…
Compare it with the server log. Is it right? [y/N] y
API key (at first the ADMIN_API_KEY from .env):
An admin key was made; ADMIN_API_KEY no longer works.
It is stored in /root/.config/tonveil/cli.json.
Admin key, shown only this once: tv_…

Folder for music below the media directory; it must exist and be empty (- to skip) [music]:
Name of the first stream (- to skip) [My Radio]:
Stream "My Radio" is running: listeners on port 8001, DJs on port 8000

User name of a first DJ (empty to skip): anna
New password:
Done. Next: upload music and set up the backup with "tonveil backup set".
```

Compare the certificate with the server log: `docker compose logs app | grep fingerprint_sha256`.

**Keep the admin key** somewhere safe. If it is ever lost, make a new one on the server with `docker compose exec app server reset-admin`.

`setup` can be run again; it leaves what exists. Check the result:

```console
$ ./tonveil status
Server https://localhost:9443: ok
Key admin (admin)

NAME      RUNNING  PROGRAM  DJ    LISTENERS  LISTENER_PORT  DJ_PORT  TITLE
My Radio  true     silence  none  0          8001           8000     My Radio

Backup: not configured
```

`silence` means: the stream is on, but there is no music yet.

<details>
<summary>The same with <code>curl</code></summary>

Prepare `server.pem` and `auth.txt` as described in the [API basics](api/README.md#basics), with the `ADMIN_API_KEY` in `auth.txt`. Then:

```sh
API=https://localhost:9443/api/v1

# 1. an admin key; the answer holds it in "secret". Put that into auth.txt.
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "admin", "role": "admin"}' "$API/keys"

# 2. a storage location
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Music", "path": "music"}' "$API/storage-locations"

# 3. a stream, and start it
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "My Radio", "autodj_enabled": true}' "$API/streams"
curl --cacert server.pem -H @auth.txt -X POST "$API/streams/$STREAM/start"

# 4. a DJ, from a file so the password is not visible, and allow it on the stream
echo '{"username": "anna", "password": "at least 10 characters"}' > dj.json
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d @dj.json "$API/djs"
curl --cacert server.pem -H @auth.txt -X PUT "$API/streams/$STREAM/djs/$DJ"
```

`$STREAM` and `$DJ` are the `id` fields of the answers.

</details>

## 2. Storage locations

A **storage location** is a directory below the media directory where Tonveil keeps audio files. `setup` made one called `Music` in `media/music`. You only write to it through Tonveil.

To add another one, for example on a network share mounted at `media/archive`:

```sh
sudo mkdir -p media/archive && sudo chown 10001:10001 media/archive
./tonveil locations add Archive archive
```

Uploads go to the location with the most free space. See [installation](installation.md) for NAS shares.

## 3. Add music

There are two ways.

**Upload one file** (API):

```sh
curl --cacert server.pem -H @auth.txt -X POST -H 'Content-Type: application/octet-stream' \
  -T "The Waves - Blue Hour.flac" \
  "$API/media?filename=The%20Waves%20-%20Blue%20Hour.flac"
```

or with `./tonveil api POST "/media?filename=song.flac" --upload song.flac`.

**Copy many files** into an import folder:

```sh
sudo mkdir -p media/incoming && sudo chown 10001:10001 media/incoming
./tonveil import-folders add Incoming incoming
sudo cp ~/music/*.mp3 media/incoming/ && sudo chown -R 10001:10001 media/incoming
./tonveil import-folders run          # or wait: every 5 minutes
```

A file is taken once it has not changed for a minute. It leaves the folder; duplicates end up in `incoming/duplicates`, broken files in `incoming/failed`.

Tonveil reads title and artist from the tags of the file, or from a name like `Artist - Title.ext`. Each new file is analysed for length, silence and loudness; then it is `ready`. Music without an artist is `needs_info` until you fill it in:

```sh
./tonveil api GET "/media?without_artist=true"
./tonveil api PATCH /media/$ID --data '{"artist": "The Waves"}'
```

As soon as music is ready it plays: new music goes into the category `Default`, the playlist `Default` plays that category, and a stream with the AutoDJ on plays that playlist.

## 4. Listen

Open the stream in any player, VLC for example:

```
http://<server>:8001/stream
https://<server>:8001/stream?format=opus&bitrate=192
```

`format` is `mp3`, `aac` or `opus`, `bitrate` 64, 96, 128, 192, 256 or 320. Put it on your website with:

```html
<audio controls src="https://radio.example:8001/stream"></audio>
```

For that, install a real certificate ([`tonveil tls set`](cli.md#tls)); browsers refuse the self-signed one.

What is on air:

```sh
./tonveil streams status "My Radio"
./tonveil api GET /streams/$STREAM/history
```

Open the listener port and the API port in your firewall as needed, see [installation](installation.md).

## 5. Jingles between the music

Upload jingles with `type=jingle`, so that they are not treated as music:

```sh
curl --cacert server.pem -H @auth.txt -X POST -H 'Content-Type: application/octet-stream' \
  -T ident.wav "$API/media?filename=Station%20-%20Ident.wav&type=jingle"
```

Then put them into a category, make a playlist of it and let it play every few songs:

```sh
./tonveil api POST /categories --data '{"name": "Jingles"}'                 # note the id: $CATEGORY
./tonveil api GET "/media?type=jingle"                                      # ids of the jingles
./tonveil api POST /categories/$CATEGORY/media --data '{"add": ["'$JINGLE'"]}'
./tonveil api POST /playlists --data \
  '{"name": "Jingles", "kind": "categories", "category_ids": ["'$CATEGORY'"]}'   # id: $PLAYLIST
./tonveil api POST /streams/$STREAM/inserts --data \
  '{"name": "Station ident", "playlist_id": "'$PLAYLIST'", "every_songs": 3}'
```

Ads work the same way with `"at_minutes": [0, 30]` for fixed times. A [schedule](api/program.md#createschedule) plays another playlist at certain times, for example a night program.

## 6. Go on air as a DJ

With the account from the setup, send a recording with `djclient`, which comes with the image (needs `ffmpeg` on your computer):

```sh
docker compose cp app:/usr/local/bin/djclient .
./djclient -url wss://<server>:8000/live -user anna -fingerprint <sha256> show.mp3
```

A DJ who connects while a title plays waits for its end. `./tonveil api POST /streams/$STREAM/dj/on-air` puts the waiting DJ on air at once. When the DJ signs off, the AutoDJ takes over again.

Live from a sound card, other programs and everything else: [DJ guide](dj.md).

## 7. What next

- [Set up the backup](backup.md)
- [Install a real certificate](cli.md#tls)
- [Make keys for other people and programs](cli.md#keys), with only the rights they need
- [Configuration](configuration.md): rotation, loudness, limits
- [Troubleshooting](troubleshooting.md)
