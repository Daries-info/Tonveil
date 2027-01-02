# Events

Instead of asking again and again, a program can keep one WebSocket open and is told what happens.

Every message is one JSON object with `type`, `at`, `data` and, for events of a stream, `stream_id`:

| `type` | `data` | Sent when |
| --- | --- | --- |
| `stream.created`, `stream.updated`, `stream.deleted` | `name` | A stream was created, changed or deleted |
| `stream.state` | `state`: `running`, `stopped` | A stream started or stopped |
| `dj.state` | `state`: `none`, `live`, `waiting`, `stalled`, `grace`; with a DJ `dj_id`, `display_name`, and `grace_until` or `on_air_at` where they apply | The DJ of a stream changed |
| `title.changed` | `title` | The text players show changed |
| `listeners.count` | `count` | The number of listeners changed, at most every 5 seconds |
| `track.started` | `playback_id`, `media_id`, `media_type`, `artist`, `title`, `duration_ms`, `source`, `schedule_id` or `insert_id` if one chose it | The AutoDJ started a title |
| `media.ready`, `media.needs_info` | `media_id` | A title was analysed |
| `media.failed` | `media_id`, `reason` | A file could not be analysed |
| `library.import` | `state`: `running`, `finished`; then the counts `imported`, `restored`, `duplicates`, `failed`, `waiting`, `errors` | An import ran |
| `library.check` | `location_id`, `state`; when finished `complete`, `missing`, `restored`, `moved`, `foreign`, `errors` | A storage location was checked |
| `backup.finished` | `snapshot`, `warnings` | A backup succeeded |
| `backup.failed` | none; see `getBackup` | A backup failed |
| `error` | `code`: `no_program`, `start_failed`, `encoder_failed`, `playlist_empty`, `playlist_too_small`, and details; `start_failed` has `message`, `error_code` and, for `port_in_use`, `details.port` | Something on a stream needs attention |

Events of the library and of the backup belong to no stream, so restricted keys do not receive them.

An example:

```json
{"type": "track.started", "at": "2026-12-26T10:08:22.969494762Z", "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
 "data": {"artist": "The Waves", "title": "Blue Hour", "media_id": "358dade1-590a-494f-baf5-8831b07c6ac2", "duration_ms": 89500, "source": "autodj", "media_type": "music", "playback_id": "7d4c1f0e-2b6a-4a19-9f0c-5f8a3f0f2c11"}}
```

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [subscribeEvents](#subscribeevents) | `GET /events` | `events:read` | WebSocket with events |

## subscribeEvents

`GET /events` · permission `events:read` (admin, manager, operator, viewer) · restricted keys: yes, only events of their streams

Opens the WebSocket. The key goes into the `Authorization` header of the upgrade request, so browsers cannot connect directly from a web page; use a program or your own backend.

The server closes with code `1008` when the key is revoked or expires, `1013` when the client reads too slowly (connect again), and `1001` when it shuts down.

For a look from the shell, `curl` (8.11 or newer) can read the messages:

```sh
curl -N --cacert server.pem -H @auth.txt wss://localhost:9443/api/v1/events
```

**Example**

The handshake of the recorded connection was answered with `HTTP/1.1 101 Switching Protocols`.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 426 | `validation_failed` | Not a WebSocket upgrade |

---

[Back to the API overview](README.md)
