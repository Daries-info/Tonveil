# Configuration

Tonveil has two kinds of configuration:

- **[Environment variables](#environment-variables)** say how the server starts: database, port, directories, language. With Docker they are in `.env`. A change needs a restart.
- **Everything else** is set while the server runs, through the [API](api/README.md) or the [command line tool](cli.md), and is stored in the database: [settings](#settings), [streams](#streams), keys, DJs, storage, certificate, country database and backup.

## Environment variables

### In `.env` (Docker Compose)

`.env` lies next to `docker-compose.yml`; [.env.example](../.env.example) lists the variables with comments. After a change run `docker compose up -d`.

| Variable | Default | Meaning |
| --- | --- | --- |
| `TONVEIL_VERSION` | `latest` | Version of the image, e.g. `0.9.0` |
| `TONVEIL_LANG` | `en` | System language, `en` or `de`: API messages, logs, the DJ messages and what players see |
| `DB_PORT` | `5432` | Port of the database; it only listens on `127.0.0.1` |
| `DB_NAME` | `tonveil` | Name of the database |
| `DB_USER` | `tonveil` | Superuser the database is created with. The server logs in as `<DB_USER>_app`, see [the database role](installation.md#the-database-role) |
| `DB_PASSWORD` | none, required | Password of the server's role, e.g. `openssl rand -hex 24` |
| `API_PORT` | `9443` | Port of the API, HTTPS only. Keep it outside the port range of the streams |
| `ADMIN_API_KEY` | empty | First admin key, at least 32 characters. Only valid while the database holds no active admin key |
| `MEDIA_ROOT` | `./media` | Directory on the host with all music; mounted to `/media`. Created if it does not exist |
| `BACKUP_ROOT` | `./backup` | Directory on the host for backups to a folder; mounted to `/backup` |
| `TONVEIL_UID` | `10001` | User the server runs as, not 0; it needs to write to the directories above. Empty ones are handed over to it |
| `TONVEIL_GID` | `10001` | Group the server runs as, not 0 |

A new `DB_PASSWORD` takes effect with `docker compose up -d`. `DB_USER` and `DB_NAME` are used when the database is created; do not change them later.

### Set by the container

Only needed when the server runs without Docker. There `DB_USER` is the role the server logs in as; give it a role that owns the database, may create databases (for `restore`) and is no superuser. The server warns if it is one.

| Variable | Default | Meaning |
| --- | --- | --- |
| `MEDIA_DIR` | `/media` | Directory all storage locations and import folders are below |
| `CACHE_DIR` | `/cache` | Scratch space for copies of titles on air |
| `BACKUP_DIR` | `/backup` | Directory folder backups are below |

### Of the programs for your computer

| Variable | Program | Meaning |
| --- | --- | --- |
| `TONVEIL_URL` | `tonveil` | Address of the server, e.g. `https://radio.example:9443` |
| `TONVEIL_API_KEY` | `tonveil` | API key |
| `TONVEIL_FINGERPRINT` | `tonveil` | SHA-256 of the certificate of the server, if it is self-signed |
| `TONVEIL_CONFIG` | `tonveil` | File where `tonveil login` stores its data |
| `XDG_CONFIG_HOME` | `tonveil` | Base directory of that file if `TONVEIL_CONFIG` is not set |
| `HOME` | `tonveil` | Used if neither of the two is set: `~/.config/tonveil/cli.json` |
| `TONVEIL_DJ_PASSWORD` | `djclient` | Password of the DJ; asked for if not set |
| `TONVEIL_LANG` | all | Language; `--lang` or `-lang` override it |

### Server commands

The server program has three commands. In the container:

| Command | How | Meaning |
| --- | --- | --- |
| `serve` | what the container runs | Start the server |
| `reset-admin` | `docker compose exec app server reset-admin` | Make a new admin key when none is left |
| `restore` | `docker compose run --rm app restore` | Bring a backup back, with the server stopped, see [backup](backup.md#restoring) |

Options: `-lang en|de` for all, `-bind ADDRESS` for `serve` (default: all addresses).

## Settings

Global settings of the server. They apply at once, without a restart.

```sh
tonveil settings get
tonveil settings set max_listeners=2000 loudness_target_lufs=-16
```

or [`PATCH /settings`](api/settings.md#updatesettings). Reading needs `settings:read`, changing `settings:write` (admin).

### Ports

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `port_range_min` | `8000` | 1024–65535 | Lowest port given to streams |
| `port_range_max` | `8999` | 1024–65535 | Highest port given to streams; above the minimum |

A new range applies to new streams; existing ones keep their ports.

### Security

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `auth_failure_limit` | `10` | 1–1000 | Failed logins of one address before it is blocked, for the API and for DJs |
| `auth_failure_window_seconds` | `300` | 10–86400 | Period over which they are counted |

### Listeners

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `max_listeners` | `10000` | 1–1000000 | Listeners of the whole server |
| `max_listeners_per_ip` | `50` | 1–1000000 | Connections of one address. Offices and mobile networks share addresses |
| `max_encoders` | `20` | 1–1000 | Encoders running at the same time over all streams. The default MP3 stream is always available on top |
| `listener_retention_days` | `90` | 32–400 | How long single listener sessions are kept; sums stay |

See [operations](operations.md) for what listeners get and how to size a server.

### Rotation

How often the AutoDJ plays music. Jingles, ads and other titles are not held back by these rules.

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `rotation_low_hours` | `24` | 0–720 | Hours before a title of level `low` plays again on a stream |
| `rotation_medium_hours` | `6` | 0–720 | The same for `medium` |
| `rotation_high_hours` | `3` | 0–720 | The same for `high` |
| `weight_low` | `1` | 1–100 | Chance of an allowed `low` title in the draw, relative to the others |
| `weight_medium` | `2` | 1–100 | The same for `medium` |
| `weight_high` | `3` | 1–100 | The same for `high` |
| `artist_distance_minutes` | `120` | 0–10080 | Minutes before the same artist plays again. Featured guests are not counted |

With a small library these rules can leave nothing to play. Then the server sends the event `error` with `playlist_too_small`, see [troubleshooting](troubleshooting.md#the-same-titles-repeat).

The level of a title is set per day, see [rotation](api/media.md#setrotation).

### Sound

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `loudness_normalization` | `true` | | Play all titles equally loud |
| `loudness_target_lufs` | `-14` | -30 to -5 | Loudness aimed at |
| `skip_silence` | `true` | | Skip silence at the start and end of titles |

### Library

| Setting | Default | Range | Meaning |
| --- | --- | --- | --- |
| `max_upload_mb` | `1024` | 1–102400 | Largest file that is taken, by upload or import |
| `import_interval_minutes` | `5` | 0–1440 | Minutes between two imports; `0` imports only on request |
| `import_batch_size` | `100` | 1–10000 | Most files one import takes, over all folders |
| `import_settle_seconds` | `60` | 1–3600 | How long a file must stay unchanged before it is imported, so that half copied files are left alone |
| `history_retention_days` | `400` | 1–36500 | How long the history of what was on air is kept |

## Streams

Each stream has settings of its own, set with [`createStream`](api/streams.md#createstream) and [`updateStream`](api/streams.md#updatestream) or `tonveil streams update NAME KEY=VALUE`.

| Field | Default | Meaning |
| --- | --- | --- |
| `name` | required | Name; also what players show when nothing plays |
| `description` | empty | Free text |
| `timezone` | `UTC` | Time zone of schedules, inserts and statistics, e.g. `Europe/Berlin` |
| `dj_port`, `listener_port` | from the range | Change needs `tonveil streams restart` |
| `autodj_enabled` | `false` | Play the library when no DJ is on air (`tonveil setup` turns it on) |
| `base_playlist_id` | default playlist | Playlist that plays all the time |
| `crossfade_ms` | `0` | How long titles overlap, up to 10000. Jingles and ads are not faded |
| `grace_seconds` | `60` | Time a DJ has to come back after losing the connection |
| `max_wait_seconds` | no limit | Longest a waiting DJ or a new schedule waits for the running title |
| `dj_buffer_ms` | `2000` | Buffer for the audio of the DJ, 200–10000 |
| `default_bitrate` | `128` | Bitrate of the MP3 stream that is always offered |
| `listener_formats` | `mp3,aac,opus` | Formats listeners may choose |
| `listener_bitrates` | `64,96,128,192,256,320` | Bitrates listeners may choose |
| `opus_titles` | `false` | Titles in the Opus stream; some players stop at a title change |

## Other things that are configured

| What | Where |
| --- | --- |
| API keys and roles | [keys](api/keys.md), [roles](api/README.md#roles-and-permissions) |
| DJ accounts | [DJ guide](dj.md) |
| Storage locations, import folders | [getting started](getting-started.md#2-storage-locations) |
| Playlists, schedules, inserts | [program](api/program.md), [playlists](api/playlists.md) |
| TLS certificate | [installation](installation.md) and [`setTls`](api/settings.md#settls) |
| Country statistics | [operations](operations.md#country-statistics-geolite2) |
| Backup | [backup](backup.md) |
