# DJ guide

How to send live audio to a Tonveil stream. This page is for DJs and for the people who give them access.

## What you need

From the person who runs the station:

- the server name and the **DJ port** of the stream, e.g. `radio.example` and `8000`
- your user name and password
- the certificate fingerprint, if the server has no certificate of a public authority

A sending program. Tonveil has its own protocol ([`tonveil.live.v1`](dj-protocol.md)) over an encrypted WebSocket; **Shoutcast and Icecast programs do not work**. `djclient`, a command line program for Linux, comes with Tonveil.

## Giving a DJ access

```sh
tonveil djs create anna display_name="Anna K."    # asks for the password
tonveil streams allow "My Radio" anna
```

`tonveil streams deny` takes the access away, `tonveil djs update anna enabled=false` disables the account. Get `djclient` with `docker compose cp app:/usr/local/bin/djclient .`.

## Sending with djclient

```sh
./djclient -url wss://radio.example:8000/live -user anna [options] FILE|-
```

The password is asked for, or taken from `TONVEIL_DJ_PASSWORD`.

| Option | Meaning |
| --- | --- |
| `-url` | `wss://host:djport/live` |
| `-user` | Your user name |
| `-fingerprint` | SHA-256 of the certificate of the server, for self-signed ones |
| `-title` | Title shown to listeners |
| `-format` | Format of the data on standard input: `mp3` (default), `aac`, `ogg_opus` or `pcm` |
| `-lang` | `en` or `de` |

### A recording

A file is converted and sent at playing speed; this needs `ffmpeg` on your computer:

```sh
./djclient -url wss://radio.example:8000/live -user anna -title "Sunday Show" show.flac
```

### Live from a sound card

With `-`, `djclient` sends what arrives on standard input, unchanged. Let `ffmpeg` record:

```sh
ffmpeg -f pulse -i default -f mp3 -b:a 192k - |
  ./djclient -url wss://radio.example:8000/live -user anna -title "Live" -
```

Use `-f alsa -i hw:0` instead of `-f pulse -i default` without PulseAudio or PipeWire.

## On air

```
Connected to My Radio
Waiting, on air in about 14 s
On air: My Radio
Finished, signed off
```

- If the AutoDJ plays a title, you wait for its end. What you send meanwhile is discarded, so that you are live when your turn comes. A recording loses its beginning that way.
- An operator can put you on air at once, or disconnect you.
- Only one DJ per stream is on air. Others are told that the stream is busy.
- If your connection drops, your place stays reserved for a while (`grace_seconds` of the stream). Connect again and you are back on air.
- If no audio arrives, the AutoDJ takes over until it comes back.
- Stop with `Ctrl+C` or let the file end.

## When it does not work

| Message | Meaning |
| --- | --- |
| `auth_failed` | Wrong user name or password |
| `not_allowed` | The account is disabled or not allowed on this stream |
| `stream_busy` | Another DJ is on air |
| `rate_limited` | Too many failed attempts; wait a few minutes |
| `blocked` | An operator disconnected you; wait a moment |
| `replaced` | The same account connected a second time |
| certificate errors | Check the address and the `-fingerprint` |
| connection refused | The stream is not running, or the port is closed by a firewall |

All codes: [protocol](dj-protocol.md#errors).
