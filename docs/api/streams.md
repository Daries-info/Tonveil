# Streams

A stream is one radio program with two ports of its own: one for DJs and one for listeners. See also [getting started](../getting-started.md) and [operations](../operations.md).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listStreams](#liststreams) | `GET /streams` | `streams:read` | Streams the key may see |
| [createStream](#createstream) | `POST /streams` | `streams:write` | Create a stream |
| [getStream](#getstream) | `GET /streams/{streamId}` | `streams:read` | One stream |
| [updateStream](#updatestream) | `PATCH /streams/{streamId}` | `streams:write` | Change a stream |
| [deleteStream](#deletestream) | `DELETE /streams/{streamId}` | `streams:write` | Delete a stream and release its ports |
| [startStream](#startstream) | `POST /streams/{streamId}/start` | `streams:control` | Start a stream and open its ports |
| [stopStream](#stopstream) | `POST /streams/{streamId}/stop` | `streams:control` | Stop a stream and close its ports |
| [restartStream](#restartstream) | `POST /streams/{streamId}/restart` | `streams:control` | Restart a stream with its stored configuration |
| [getStreamStatus](#getstreamstatus) | `GET /streams/{streamId}/status` | `streams:read` | What a stream is doing right now |
| [disconnectDj](#disconnectdj) | `POST /streams/{streamId}/dj/disconnect` | `streams:control` | Disconnect the DJ or free a reserved place |
| [listDjBlocks](#listdjblocks) | `GET /streams/{streamId}/dj/blocks` | `djs:read` | DJs who are kept out after a disconnect |
| [liftDjBlock](#liftdjblock) | `DELETE /streams/{streamId}/dj/blocks/{djId}` | `streams:control` | Let a blocked DJ connect again |

## listStreams

`GET /streams` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: yes, only their streams

All streams, the oldest first. A restricted key gets only its own.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams"
```

Answer `200`:

```json
{
  "items": [
    {
      "autodj_enabled": true,
      "base_playlist_id": "72294686-b785-4e4b-a297-82e9f98d6c33",
      "created_at": "2026-12-26T10:08:22.522843Z",
      "crossfade_ms": 0,
      "default_bitrate": 128,
      "description": "",
      "dj_buffer_ms": 2000,
      "dj_port": 8200,
      "grace_seconds": 30,
      "id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
      "listener_bitrates": [64, 96, 128, 192, 256, 320],
      "listener_formats": ["mp3", "aac", "opus"],
      "listener_port": 8201,
      "max_wait_seconds": null,
      "name": "My Radio",
      "opus_titles": false,
      "restart_required": false,
      "timezone": "Europe/Berlin",
      "updated_at": "2026-12-26T10:08:22.522843Z"
    },
    {
      "autodj_enabled": false,
      "base_playlist_id": null,
      "created_at": "2026-12-26T10:08:22.530889Z",
      "crossfade_ms": 0,
      "default_bitrate": 128,
      "description": "",
      "dj_buffer_ms": 2000,
      "dj_port": 8202,
      "grace_seconds": 60,
      "id": "ec56d1c1-2c49-41aa-89fa-1f475662447b",
      "listener_bitrates": [64, 96, 128, 192, 256, 320],
      "listener_formats": ["mp3", "aac", "opus"],
      "listener_port": 8203,
      "max_wait_seconds": null,
      "name": "Second",
      "opus_titles": false,
      "restart_required": false,
      "timezone": "UTC",
      "updated_at": "2026-12-26T10:08:22.530889Z"
    }
  ]
}
```

## createStream

`POST /streams` · permission `streams:write` (admin, manager) · restricted keys: no

Creates a stream. Without ports, the next two free ones of the port range are taken: first the DJ port, then the listener port. The new stream does not run yet: start it with `startStream`.

Listeners connect to `http(s)://host:<listener_port>/stream`, optionally with `?format=mp3|aac|opus&bitrate=64|96|128|192|256|320`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name of the stream; also the title players see when nothing plays |
| `description` | string (max 1000 chars) |  | Free text |
| `timezone` | string (default UTC) |  | IANA time zone for schedules, inserts and statistics, e.g. `Europe/Berlin` |
| `dj_port` | integer (1024–65535) |  | Port DJs connect to; assigned from the port range if left out |
| `listener_port` | integer (1024–65535) |  | Port listeners connect to; assigned from the port range if left out |
| `grace_seconds` | integer (0–3600, default 60) |  | How long a DJ who lost the connection may come back before the program moves on |
| `max_wait_seconds` | integer (1–86400) or `null` |  | Longest wait of a DJ or schedule for the title on air to end; `null` = no limit |
| `crossfade_ms` | integer (0–10000, default 0) |  | How long titles overlap, 0 = off |
| `dj_buffer_ms` | integer (200–10000, default 2000) |  | Audio of the DJ that is collected before it goes on air; more bridges worse connections and adds delay |
| `default_bitrate` | `128` \| `192` \| `256` \| `320` |  | Bitrate of the MP3 stream that is always offered, kbit/s |
| `listener_formats` | array of `mp3` \| `aac` \| `opus` |  | Formats listeners may choose |
| `listener_bitrates` | array of `64` \| `96` \| `128` \| `192` \| `256` \| `320` |  | Bitrates listeners may choose |
| `opus_titles` | boolean |  | Titles are put into the Ogg stream of Opus listeners |
| `autodj_enabled` | boolean (default false) |  | Whether the server plays the library when no DJ is on air |
| `base_playlist_id` | uuid or `null` |  | Playlist that plays all the time; `null` for the default playlist |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "My Radio", "timezone": "Europe/Berlin", "autodj_enabled": true, "base_playlist_id": "72294686-b785-4e4b-a297-82e9f98d6c33", "grace_seconds": 30}' \
  "$API/streams"
```

Answer `201`:

```json
{
  "autodj_enabled": true,
  "base_playlist_id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "created_at": "2026-12-26T10:08:22.522843Z",
  "crossfade_ms": 0,
  "default_bitrate": 128,
  "description": "",
  "dj_buffer_ms": 2000,
  "dj_port": 8200,
  "grace_seconds": 30,
  "id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "listener_bitrates": [64, 96, 128, 192, 256, 320],
  "listener_formats": ["mp3", "aac", "opus"],
  "listener_port": 8201,
  "max_wait_seconds": null,
  "name": "My Radio",
  "opus_titles": false,
  "restart_required": false,
  "timezone": "Europe/Berlin",
  "updated_at": "2026-12-26T10:08:22.522843Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Unknown time zone, blank name, port outside the range or both ports equal; `details.field` and `details.rule` say which ([rules](README.md#errors)) |
| 409 | `port_in_use` | A given port is taken; `details.port` names it |
| 409 | `port_range_exhausted` | No free port in the range |
| 409 | `conflict` | `base_playlist_id` is unknown or belongs to another stream |

## getStream

`GET /streams/{streamId}` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

The settings of one stream. What it is doing right now is in `getStreamStatus`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51"
```

Answer `200`:

```json
{
  "autodj_enabled": true,
  "base_playlist_id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "created_at": "2026-12-26T10:08:22.522843Z",
  "crossfade_ms": 0,
  "default_bitrate": 128,
  "description": "",
  "dj_buffer_ms": 2000,
  "dj_port": 8200,
  "grace_seconds": 30,
  "id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "listener_bitrates": [64, 96, 128, 192, 256, 320],
  "listener_formats": ["mp3", "aac", "opus"],
  "listener_port": 8201,
  "max_wait_seconds": null,
  "name": "My Radio",
  "opus_titles": false,
  "restart_required": false,
  "timezone": "Europe/Berlin",
  "updated_at": "2026-12-26T10:08:22.522843Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## updateStream

`PATCH /streams/{streamId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Changes only the fields that are sent. Most changes apply to the running stream at once. A port change needs `restartStream`; until then `restart_required` is `true`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `description` | string (max 1000 chars) |  | Free text |
| `timezone` | string |  | IANA time zone for schedules, inserts and statistics |
| `dj_port` | integer (1024–65535) |  | Port DJs connect to |
| `listener_port` | integer (1024–65535) |  | Port listeners connect to (HTTP and HTTPS) |
| `grace_seconds` | integer (0–3600) |  | How long a DJ who lost the connection may come back before the program moves on |
| `max_wait_seconds` | integer (1–86400) or `null` |  | Longest wait of a DJ or schedule for the title on air to end; `null` = no limit |
| `crossfade_ms` | integer (0–10000) |  | How long titles overlap, 0 = off |
| `dj_buffer_ms` | integer (200–10000) |  | Applies from the next DJ connection |
| `default_bitrate` | `128` \| `192` \| `256` \| `320` |  | Bitrate of the MP3 stream that is always offered, kbit/s |
| `listener_formats` | array of `mp3` \| `aac` \| `opus` |  | Formats listeners may choose |
| `listener_bitrates` | array of `64` \| `96` \| `128` \| `192` \| `256` \| `320` |  | Bitrates listeners may choose |
| `opus_titles` | boolean |  | Titles are put into the Ogg stream of Opus listeners |
| `autodj_enabled` | boolean |  | Switching off takes effect at the end of the running title |
| `base_playlist_id` | uuid or `null` |  | Playlist that plays all the time; `null` for the default playlist |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"description": "Music all day", "crossfade_ms": 2000}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51"
```

Answer `200`:

```json
{
  "autodj_enabled": true,
  "base_playlist_id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "created_at": "2026-12-26T10:08:22.522843Z",
  "crossfade_ms": 2000,
  "default_bitrate": 128,
  "description": "Music all day",
  "dj_buffer_ms": 2000,
  "dj_port": 8200,
  "grace_seconds": 30,
  "id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "listener_bitrates": [64, 96, 128, 192, 256, 320],
  "listener_formats": ["mp3", "aac", "opus"],
  "listener_port": 8201,
  "max_wait_seconds": null,
  "name": "My Radio",
  "opus_titles": false,
  "restart_required": false,
  "timezone": "Europe/Berlin",
  "updated_at": "2026-12-26T10:08:22.542672Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Unknown time zone, blank name, port outside the range or both ports equal; `details.field` and `details.rule` say which ([rules](README.md#errors)) |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `port_in_use` | The new port is taken; `details.port` names it |
| 409 | `conflict` | The playlist cannot be used by this stream |

## deleteStream

`DELETE /streams/{streamId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Stops the stream and deletes it with its ports, schedules, inserts, own playlists, history and listener statistics. Titles of the library are not touched.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/streams/ec56d1c1-2c49-41aa-89fa-1f475662447b"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## startStream

`POST /streams/{streamId}/start` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Opens the ports. A started stream is started again after a restart of the server.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/start"
```

Answer `200`:

```json
{
  "dj": {
    "state": "none"
  },
  "enabled": true,
  "listeners": 0,
  "program": "silence",
  "restart_required": false,
  "running": true,
  "title": "My Radio"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `port_in_use` | Another program holds one of the ports; `details.port` names it |

## stopStream

`POST /streams/{streamId}/stop` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Closes the ports and disconnects DJ and listeners. The stream stays stopped after a restart of the server.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/stop"
```

Answer `200`:

```json
{
  "dj": {
    "state": "none"
  },
  "enabled": false,
  "listeners": 0,
  "program": "offline",
  "restart_required": false,
  "running": false,
  "title": ""
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## restartStream

`POST /streams/{streamId}/restart` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Stops and starts the stream with its stored settings; needed after a port change. A stopped stream is started.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/restart"
```

Answer `200`:

```json
{
  "dj": {
    "state": "none"
  },
  "enabled": true,
  "listeners": 0,
  "program": "silence",
  "restart_required": false,
  "running": true,
  "title": "My Radio"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `port_in_use` | Another program holds one of the ports; `details.port` names it |

## getStreamStatus

`GET /streams/{streamId}/status` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

What the stream is doing: who is on air, which title plays and comes next, how many listen.

**Example**

While the AutoDJ plays:

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/status"
```

Answer `200`:

```json
{
  "dj": {
    "state": "none"
  },
  "enabled": true,
  "listeners": 1,
  "next": {
    "artist": "The Waves",
    "duration_ms": 95000,
    "insert_id": null,
    "media_id": "3bde58b9-6a8f-4727-b747-9128147aeee1",
    "media_type": "music",
    "playback_id": "0b0c6f5e-93d4-4c0e-8a7e-1f7f0a9d3c52",
    "schedule_id": null,
    "source": "autodj",
    "title": "Low Tide"
  },
  "program": "autodj",
  "restart_required": false,
  "running": true,
  "title": "The Waves - Blue Hour",
  "track": {
    "artist": "The Waves",
    "duration_ms": 89500,
    "insert_id": null,
    "media_id": "358dade1-590a-494f-baf5-8831b07c6ac2",
    "media_type": "music",
    "playback_id": "7d4c1f0e-2b6a-4a19-9f0c-5f8a3f0f2c11",
    "position_ms": 4980,
    "schedule_id": null,
    "source": "autodj",
    "title": "Blue Hour"
  },
  "variants": [
    {
      "bitrate": 192,
      "format": "aac",
      "listeners": 1
    }
  ]
}
```

While a DJ is on air:

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/status"
```

Answer `200`:

```json
{
  "dj": {
    "display_name": "Anna K.",
    "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
    "state": "live"
  },
  "enabled": true,
  "listeners": 1,
  "next": {
    "artist": "North",
    "duration_ms": 90000,
    "insert_id": null,
    "media_id": "50dd7064-483b-4839-89b1-3cb9345e08d1",
    "media_type": "music",
    "playback_id": "c2a9e8b4-5d17-4f62-b3a0-8e41d6c7a905",
    "schedule_id": null,
    "source": "autodj",
    "title": "Daylight"
  },
  "program": "dj",
  "restart_required": false,
  "running": true,
  "title": "Anna - Live",
  "variants": [
    {
      "bitrate": 192,
      "format": "aac",
      "listeners": 1
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## disconnectDj

`POST /streams/{streamId}/dj/disconnect` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Disconnects the DJ of a stream, on air or waiting. The DJ cannot come back to this stream for `block_seconds` (0 to 86400; 60 if the body is left out), unless the block is [lifted](#liftdjblock). To keep someone out for good, use `revokeStreamDj` or disable the account.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `block_seconds` | integer (0–86400, default 60) |  | How long this DJ is kept out, 60 if left out |
| `dj_id` | uuid |  | DJ who is meant, `dj.id` of the status |
| `dj_state` | `live`, `waiting`, `stalled`, `grace` |  | State the DJ had. A waiting DJ who went on air meanwhile is not cut off, nor is one seen as `stalled` or `grace` who is `live` again. A `live` one who is now `stalled` or in `grace` is |

Without `dj_id` and `dj_state` whoever holds the place is disconnected. Servers
up to version 0.9.4 refuse the two fields with `validation_failed`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/dj/disconnect"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `no_dj` | No DJ is connected |
| 409 | `changed` | Not the DJ of `dj_id`, waiting where `dj_state` says on air or the other way round, or `live` again after `stalled` or `grace` |

## listDjBlocks

`GET /streams/{streamId}/dj/blocks` · permission `djs:read` (admin, manager, operator) · restricted keys: only their own streams

The DJs who are kept out of a stream after [disconnectDj](#disconnectdj), the next block to end first. Blocks are not stored: a restart of the server lifts them all.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/dj/blocks"
```

Answer `200`:

```json
{
  "items": [
    {
      "dj_id": "6f0c6c0a-1c8e-4f0e-9d59-4a2f7b1f6a10",
      "display_name": "Anna",
      "until": "2026-12-26T11:08:22.969494762Z"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## liftDjBlock

`DELETE /streams/{streamId}/dj/blocks/{djId}` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Lets a blocked DJ connect again.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/dj/blocks/6f0c6c0a-1c8e-4f0e-9d59-4a2f7b1f6a10"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, a restricted key without access to it, or no block of this DJ is running |

## Objects

Fields of the answers on this page.

### Stream

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `description` | string | Free text |
| `timezone` | string | IANA time zone for schedules, inserts and statistics |
| `dj_port` | integer | Port DJs connect to |
| `listener_port` | integer | Port listeners connect to (HTTP and HTTPS) |
| `grace_seconds` | integer | How long a DJ who lost the connection may come back before the program moves on |
| `max_wait_seconds` | integer or `null` | Longest wait of a DJ or schedule for the title on air to end; `null` = no limit |
| `crossfade_ms` | integer | How long titles overlap, 0 = off |
| `dj_buffer_ms` | integer | Audio of the DJ that is collected before it goes on air; more bridges worse connections and adds delay |
| `default_bitrate` | integer | Bitrate of the MP3 stream that is always offered, kbit/s |
| `listener_formats` | array of string | Formats listeners may choose |
| `listener_bitrates` | array of integer | Bitrates listeners may choose |
| `opus_titles` | boolean | Titles are put into the Ogg stream of Opus listeners |
| `autodj_enabled` | boolean | Whether the server plays the library when no DJ is on air |
| `base_playlist_id` | uuid or `null` | Playlist that plays all the time; `null` for the default playlist |
| `restart_required` | boolean | A change only takes effect after `restartStream` |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

### StreamStatus

| Field | Type | Meaning |
| --- | --- | --- |
| `running` | boolean | The ports are open |
| `enabled` | boolean | The stream is meant to run and is started with the server |
| `program` | `offline` \| `silence` \| `dj` \| `autodj` | What is on air: `offline`, `silence`, `dj` or `autodj` |
| `dj` | object | `state` (`none`, `live`, `waiting`, `stalled`, `grace`), and if there is a DJ `id`, `display_name`, `grace_until`, `on_air_at` |
| `track` | `Track` object | Title of the AutoDJ that is playing |
| `next` | `Track` object | Title the AutoDJ plays next |
| `title` | string | The text players show |
| `listeners` | integer | Listeners right now |
| `variants` | array of object | Encoders that are running, each with `format`, `bitrate`, `listeners` |
| `restart_required` | boolean | A change only takes effect after `restartStream` |
| `last_error` | string | Why the stream could not be started, in the language of the server |
| `last_error_code` | string | Code of `last_error`: `port_in_use` or `internal`; more may follow |
| `last_error_details` | object | For `port_in_use` the `port` that is taken; absent otherwise |

### DjBlock

| Field | Type | Meaning |
| --- | --- | --- |
| `dj_id` | uuid | DJ account |
| `display_name` | string | Display name |
| `until` | time | End of the block |

### Track

| Field | Type | Meaning |
| --- | --- | --- |
| `playback_id` | uuid | This start of the title, for [skipTrack](program.md#skiptrack). The same title gets a new one each time |
| `media_id` | uuid | Title of the library |
| `media_type` | `music` \| `jingle` \| `ad` \| `other` | Type of the title |
| `artist` | string | Artist |
| `title` | string | Title |
| `duration_ms` | integer | Length |
| `position_ms` | integer | Only for the running title |
| `source` | `autodj` \| `insert` | Chosen by the AutoDJ (`autodj`) or by an insert (`insert`) |
| `schedule_id` | uuid or `null` | Schedule that chose the title |
| `insert_id` | uuid or `null` | Insert that chose the title |

A title that continues after a DJ lost the connection keeps its `playback_id`,
one that continues after a restart gets a new one. The one of `next` may change
until the title starts.

---

[Back to the API overview](README.md)
