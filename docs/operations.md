# Running Tonveil

See also [installation](installation.md), [configuration](configuration.md),
[backup](backup.md) and [troubleshooting](troubleshooting.md).

## Day to day

- **Health:** `GET /api/v1/health` answers `200` while the server and its
  database work; it needs no key and suits a monitoring system.
- **What happens:** `docker compose logs app`, and the [events](api/events.md)
  for programs. `error` events name streams that need attention.
- **Who changed what:** the [change log](api/audit.md).
- **Files:** every title is one file below its storage location, named after the
  title ID; after a [replacement](api/media.md#replacemediafile) the name ends
  in `~1`, `~2` and so on. Do not rename or add files there by hand. Moving
  them between storage locations is noticed by a
  [check](api/storage.md#checklocation).
- **Disk space:** each location keeps `reserve_mb` free. A replacement needs room
  for the old and the new file at once.
- **Backup:** `tonveil status` shows the last and the next run. Try
  `restore -verify` now and then, see [backup](backup.md#look-and-check).

## What listeners get

`http(s)://<host>:<listener_port>/stream?format=aac&bitrate=192`

- `format`: `mp3` (default), `aac` or `opus`. `bitrate`: 64, 96, 128, 192, 256 or 320;
  the default is the `default_bitrate` of the stream.
- At 64 and 96 kbit/s MP3 sounds clearly worse than AAC or Opus.
- A stream offers what `listener_formats` and `listener_bitrates` say. MP3 at
  the default bitrate is always offered.
- Each stream runs one encoder per variant that somebody hears. MP3 at the
  default bitrate does not count against `max_encoders` (default 20), so it is
  always available.
- One address (IPv6: a /64) may hear at most two other variants of a stream at
  the same time.
- Titles: ICY metadata for MP3 and AAC (send `Icy-MetaData: 1`). Opus carries
  titles only with `opus_titles`, as a new Ogg link per title. According to an
  open bug report, Firefox stops playing at such a change, so it is off by
  default.

## Listener statistics

`GET /api/v1/streams/{id}/statistics` returns sums only.

- A listener counts after 10 seconds. Shorter connections add only their bytes.
  Reconnecting within 30 seconds continues the session. Two connections of the
  same address and player to the same variant are one listener; both listening
  times count.
- Sums are written once a minute. Different listeners are counted every five
  minutes per day and every hour per month.
- Returning means: the same pseudonym had a session on an earlier day (in the
  time zone of the stream) within `listener_retention_days` (32–400, default
  90). Sums are kept for good and are deleted with their stream.
- New sessions of one address are counted up to 200 per hour, or four times
  `max_listeners_per_ip` if that is more.

### Privacy

Listener addresses are not stored and not logged. What is stored is a
pseudonym: an HMAC of address and user agent with a secret key that lives in
the database. **Whoever can read a database backup also holds the key** and can
find the address behind a pseudonym by trying all IPv4 addresses. Keep backups
encrypted (the default), or leave the statistics out of them
(`--statistics=false`), see [backup](backup.md#what-is-saved).

## Country statistics (GeoLite2)

Without a database the country is empty.

1. Create a free GeoLite account at
   <https://www.maxmind.com/en/geolite2/signup> and a license key in the account
   settings.
2. Send both to the server. Put them into a file rather than the command line,
   so they stay out of the shell history:

   ```sh
   # auth.txt:   Authorization: Bearer tv_...
   # geoip.json: {"account_id": "123456", "license_key": "..."}
   curl -k -X PUT https://<host>:9443/api/v1/geoip -H @auth.txt \
        -H 'Content-Type: application/json' --data @geoip.json
   rm auth.txt geoip.json
   ```

3. `GET /api/v1/geoip` shows `database_built_at`, or `last_error`.

The server looks for a new database every day and drops one that is older than
30 days. The license key is stored in the database and never shown again.
`DELETE /api/v1/geoip` removes account and database.

The download follows the permalinks of MaxMind. It has been tested against a
stand-in server only; check `GET /api/v1/geoip` after entering a real account.

Programs that show the country numbers must show this notice:
*This product includes GeoLite Data created by MaxMind, available from
<https://www.maxmind.com>*

## Sizing for many listeners

**Bandwidth** is the first limit. Audio alone, without TCP and TLS overhead:

| Listeners | 128 kbit/s | 320 kbit/s |
|---|---|---|
| 1,000 | 128 Mbit/s | 320 Mbit/s |
| 10,000 | 1.3 Gbit/s | 3.2 Gbit/s |

**Encoders** cost CPU per stream and variant, not per listener. Measured with
music on the development machine, in percent of one core: MP3 about 2 %, AAC
about 3 %, Opus about 1.5 %, and about 40 MB of memory each. 20 streams with
their default variant plus 20 further encoders need roughly one core.

**Listeners.** Measured on a shared 2-core virtual machine, with server and
load generator together limited to one core:

| Listeners | Server CPU | Server memory |
|---|---|---|
| 4,000 over all 12 variants of one stream | 0.49 cores | 220 MB |
| 6,000 MP3 128, 6,000 sessions written to the statistics | 0.70 cores | 289 MB |

Stopping the server with 6,000 listeners connected took about 1 second,
including the last write of the statistics.

**This does not prove that a server carries 10,000 listeners.** Test on the
target machine and network.

Set on the server:

- `max_listeners` (default 10,000) and `max_listeners_per_ip` (default 50) via
  `PATCH /api/v1/settings`.
- Open files: the Compose files allow 65,536. Without Docker use
  `LimitNOFILE=65536` or `ulimit -n`.
- `sysctl net.core.somaxconn=4096` if it is lower, for many listeners arriving
  at once.
- Each connection has a send buffer of at most about 512 KB in the kernel. It
  is nearly empty for a healthy listener; `net.ipv4.tcp_mem` limits the total.

No reverse proxy: listeners connect to Tonveil directly. Behind a proxy,
country, returning listeners and the limits per address would all see the
proxy.

## Load test

`loadtest`, which comes with the image, connects many listeners and reports the time to the first audio,
pauses, data rate and failures. It exits with an error if a connection failed.

```sh
docker compose cp app:/usr/local/bin/loadtest .
```

1. Create a test stream and start it. Without a program the encoders compress
   silence, which makes AAC and Opus much smaller than real audio. Let a DJ or
   the AutoDJ play.
2. Raise `max_listeners_per_ip` for the test and set it back afterwards. Raise
   `max_listeners` too: it counts every listener of the server, so at exactly
   10,000 one real listener makes a test with 10,000 fail.
3. **On the server itself**, spread the connections over local source addresses.
   With as many sources as variants, each source takes one variant:

   ```sh
   ./loadtest -url http://127.0.0.1:<listener_port> -listeners 10000 -rate 250 -duration 5m \
       -sources 12 -pid "$(pgrep -f 'server serve')" \
       -variants mp3:128,mp3:192,mp3:256,mp3:320,aac:128,aac:192,aac:256,aac:320,opus:128,opus:192,opus:256,opus:320
   ```

   This leaves the network out.
4. **From other machines**, which is the test that counts: one address may only
   hear the default variant and two others per stream, so give each generator
   at most three variants, or use several streams (`-url` takes a
   comma-separated list). Watch the network interface of the server.

While it runs, look for `the stream fell behind, audio was skipped` in the
server log: it means all listeners of that stream lost audio.

```sh
docker compose logs app | grep 'fell behind'
```
