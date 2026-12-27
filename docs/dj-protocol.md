# DJ protocol `tonveil.live.v1`

How a program sends live audio to a Tonveil stream. `djclient`, which comes
with the image, is the reference implementation. This page is for people who write a sending program;
DJs who just want to go on air read the [DJ guide](dj.md).

## Connection

- `wss://<host>:<dj_port>/live` (TLS only). `dj_port` is part of the stream
  (`GET /api/v1/streams/{id}`).
- The client offers the WebSocket subprotocol `tonveil.live.v1`.
- A new server uses a self-signed certificate. Either install your own
  (`PUT /api/v1/tls`) or pin the SHA-256 fingerprint (`GET /api/v1/tls`).
- The port only accepts connections while the stream is running.
- One address may hold 8 connections to a port, and 8 that are not logged in yet
  across all ports. A login has to be done within 30 seconds. When 256
  connections wait to log in, the oldest one of the address with the most is
  closed for a new one. An attack from very many addresses at once can still
  keep a DJ waiting; a firewall that only lets your DJs reach the DJ ports
  prevents that.

Text messages are JSON. Binary messages are audio.

## Log in

The first message must arrive within 10 seconds and may be at most 4 KiB:

```json
{"type": "hello", "username": "anna", "password": "...", "format": "mp3"}
```

| `format`   | Binary messages contain                                   |
|------------|-----------------------------------------------------------|
| `mp3`      | an MP3 stream                                             |
| `aac`      | AAC with ADTS headers                                     |
| `ogg_opus` | an Ogg Opus stream, preferably with pages of 20 ms        |
| `pcm`      | signed 16-bit little-endian, 48 kHz, stereo, no header    |

The server answers with `welcome` or `error`:

```json
{"type": "welcome", "stream": "Radio", "state": "live", "buffer_ms": 2000, "grace_seconds": 60}
```

`state` says whether the DJ is on air. Listeners hear the audio of a DJ on air
once the buffer of `buffer_ms` is filled.

## States

A DJ who connects while the AutoDJ plays a title waits for its end. Start
sending at once nevertheless: the audio is read and discarded until then, so it
is current the moment the DJ goes on air. A program that sends a recording loses
its beginning this way.

| `state`   | Meaning                                                             |
|-----------|---------------------------------------------------------------------|
| `live`    | on air                                                              |
| `waiting` | a title plays; the DJ follows at its end                            |
| `stalled` | no audio arrives, the AutoDJ plays; 3 s of steady audio bring the DJ back |

The server sends every change. Only the latest state is kept if the client reads
slowly.

```json
{"type": "state", "state": "waiting", "on_air_in_ms": 42000}
```

`on_air_in_ms` is an estimate, given with `waiting` here and in `welcome`. The
client counts it down itself. An operator can end the wait at once, and a stream
can limit it.

A connected DJ who sends no audio for `grace_seconds` is disconnected with
`no_audio`; if `grace_seconds` is shorter than `buffer_ms` plus 10 seconds, that
sum counts instead. This also applies to a DJ who never sent any.

Clients ignore message types and fields they do not know.

## Sending

- Send audio **at playing speed**. A burst of about 15 seconds is accepted, for
  example after a network stall; audio piling up beyond the buffer is cut.
- Binary messages may be at most 64 KiB. Cut them anywhere; they are joined to
  one stream.
- Set the current title at any time. It reaches listeners together with the audio
  sent after it:

```json
{"type": "title", "title": "Artist - Song"}
```

- Sign off with `bye`, then wait for the server to close the connection:

```json
{"type": "bye"}
```

- Keep reading from the socket. The server sends pings every 10 seconds, which
  most WebSocket libraries only answer while reading.

The server reports the buffer level every 2 seconds:

```json
{"type": "buffer", "fill_ms": 1980}
```

## Losing the connection

If the connection of a DJ on air ends without `bye`, the place stays reserved for
this DJ for `grace_seconds`. Buffered audio still plays, then the AutoDJ takes
over. A DJ who reconnects within that time is back on air after 3 s of steady
audio, or at once if nothing else plays; other DJs get `slot_reserved`. A DJ who
was only waiting loses the place.

A second connection of the same DJ takes over. The old one receives `replaced`
and **must not reconnect automatically**, or two programs would push each other
out forever.

## Errors

The server sends the reason and closes the connection. `code` never changes,
`message` follows the system language.

```json
{"type": "error", "code": "stream_busy", "message": "Another DJ is sending to this stream"}
```

| Code                 | Meaning                                       | Reconnect automatically?     |
|----------------------|-----------------------------------------------|------------------------------|
| `auth_failed`        | wrong name or password                        | no                           |
| `not_allowed`        | account disabled or not allowed on the stream | no                           |
| `stream_busy`        | another DJ is on air                          | later                        |
| `slot_reserved`      | reserved for a DJ who lost the connection     | later                        |
| `blocked`            | disconnected by an operator                   | no                           |
| `rate_limited`       | too many attempts                             | later                        |
| `bad_message`        | invalid message                               | no                           |
| `unsupported_format` | unknown format, or the data does not match it | no                           |
| `too_fast`           | audio arrived much faster than it plays       | yes                          |
| `no_audio`           | no audio arrived for too long                 | once the source works again  |
| `replaced`           | a newer connection of this DJ took over       | **no**                       |
| `decoder_failed`     | processing failed on the server               | yes                          |
| `stream_stopped`     | the stream was stopped or restarted           | later, with growing pauses   |

Messages that are too large end the connection with the WebSocket status 1009
and no `error` message.

## Example with djclient

```sh
export TONVEIL_DJ_PASSWORD=...
# A file, converted and sent in real time (needs ffmpeg on this machine)
djclient -url wss://radio.example:8000/live -user anna -fingerprint <sha256> show.mp3

# The sound card, already encoded by ffmpeg
ffmpeg -f pulse -i default -f mp3 -b:a 192k - |
  djclient -url wss://radio.example:8000/live -user anna -title "Live" -
```
