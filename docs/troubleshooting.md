# Troubleshooting

Start with these:

```sh
docker compose ps
docker compose logs --tail 100 app
./tonveil status
```

The server logs requests without client addresses and keys.

## The server does not start

| Log says | Do |
| --- | --- |
| `DB_PASSWORD is missing` | Set it in `.env` |
| password authentication failed | Run `docker compose up -d`, not only `restart`: `db-setup` gives the role the password in `.env` |
| `db-setup` failed, the server is not started | `docker compose logs db-setup` |
| address already in use | `API_PORT` or `DB_PORT` is taken by another program; change it in `.env` |
| `ADMIN_API_KEY needs at least 32 characters` | `openssl rand -hex 32` |
| `directory (MEDIA_ROOT) is not usable` or `(BACKUP_ROOT) is not writable` | The folder has content and belongs to another user; run the command the message names. On a network share set the owner on the share |
| `TONVEIL_UID and TONVEIL_GID must be numbers above 0` | Correct them in `.env` |

## I cannot log in

- **`unauthorized` with the key from `.env`:** it stopped working when the first admin key was made. Use that key, or make a new one: `docker compose exec app server reset-admin`.
- **`rate_limited`:** too many wrong keys from your address; wait five minutes.
- **The certificate changed:** `tonveil` refuses on purpose. If you installed a new one, or the server was reinstalled, run `tonveil login` again and compare the fingerprint with the server log.
- **curl: certificate problem:** fetch `server.pem` as in the [API basics](api/README.md#certificate) and use the name it is valid for (`localhost` on the server).

## The stream is silent

`./tonveil streams status "My Radio"` shows `program`:

- `offline`: the stream is stopped: `./tonveil streams start "My Radio"`.
- `silence`: nothing can be played. Check in this order:
  - Is the AutoDJ on? `./tonveil streams update "My Radio" autodj_enabled=true`
  - Are there titles with state `ready`? `./tonveil api GET /media`. `needs_info` lacks the artist; `failed` shows the reason in `error`.
  - Is the storage location available? `./tonveil locations list`. An unmounted share shows `available false`.
  - Does the base playlist hold them? New music is in the category `Default`.

## The same titles repeat

The rotation rules keep a title and its artist away for a while ([rotation](configuration.md#rotation)). With a small library they leave nothing to choose; the server then plays the least bad one and sends the event `error` with `playlist_too_small`. Add more music, or lower `rotation_low_hours` and `artist_distance_minutes`.

## Listeners cannot connect

- Is the listener port open in the firewall? `./tonveil streams show "My Radio"` shows it.
- Browsers refuse a self-signed certificate on `https`. Install a [certificate](cli.md#tls) or use `http`.
- `503` or a refused connection with many listeners: see `max_listeners`, `max_listeners_per_ip` and `max_encoders` ([listeners](configuration.md#listeners)). Behind one office or mobile network many listeners share an address.
- No reverse proxy between listeners and Tonveil: all of them would seem to come from one address.

## Listeners hear gaps

```sh
docker compose logs app | grep 'fell behind'
```

The server could not produce audio fast enough: check CPU load, and whether the music is on a slow share. Otherwise the network of the server is the usual limit, see [sizing](operations.md#sizing-for-many-listeners).

## A DJ cannot send

See the [DJ guide](dj.md#when-it-does-not-work).

## Upload or import fails

| Error | Meaning |
| --- | --- |
| `duplicate` | The library has this audio already; `details.media_id` names it |
| `no_space` | No location has room beyond its `reserve_mb` |
| `location_unavailable` | The directory is not mounted or not there |
| `no_location` | No storage location is set up: `tonveil setup` or `tonveil locations add` |
| `read_only` | The server cannot write: `sudo chown -R 10001:10001 media` |
| `too_large` | Raise `max_upload_mb` |
| `unsupported_format` | Not an audio file `ffmpeg` can read |
| Files stay in the import folder | They changed less than `import_settle_seconds` ago, or the server cannot remove them (ownership) |
| Files are in `failed/` | Broken or too large; the log says which |
| Files are in `duplicates/` | The library has them already |

## The backup fails

`./tonveil backup show` shows `last_error` and `warnings`.

| Message | Meaning |
| --- | --- |
| cannot write to a directory | `sudo chown 10001:10001 backup` |
| the marker is missing | The share is not mounted, or the directory was emptied. Mount it, or set the target again |
| the target belongs to another installation | Intended? Then `tonveil backup set --adopt` |
| the host key changed | Make sure it is your server, then give the new one with `--host-key` |
| warnings about files | These files could not be read and are not in the snapshot |

## Countries stay empty

Without a MaxMind account there are none ([GeoLite2](operations.md#country-statistics-geolite2)). With one, see `last_error` in `./tonveil geoip show`. Listeners from private networks have no country.

## Asking for help

Include the version (`docker compose exec app tonveil version`), what you did, what happened, and the log lines around it. Do not include keys, passwords or `.env`.
