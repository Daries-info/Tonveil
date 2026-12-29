# Program: AutoDJ, schedules, inserts and history

What a stream plays when no DJ is on air. The **base playlist** of the stream plays all the time. A **schedule** replaces it during a time window. An **insert** puts titles between others, such as a jingle every few songs or ads at fixed minutes. A DJ who connects takes over after the running title.

Times of schedules and inserts are local times of the stream (`timezone`).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [skipTrack](#skiptrack) | `POST /streams/{streamId}/autodj/skip` | `streams:control` | Fade out the running title and play the next |
| [putDjOnAir](#putdjonair) | `POST /streams/{streamId}/dj/on-air` | `streams:control` | Put the waiting DJ on air now |
| [listSchedules](#listschedules) | `GET /streams/{streamId}/schedules` | `streams:read` | Schedules of a stream |
| [createSchedule](#createschedule) | `POST /streams/{streamId}/schedules` | `streams:write` | Play a playlist at certain times |
| [updateSchedule](#updateschedule) | `PATCH /streams/{streamId}/schedules/{scheduleId}` | `streams:write` | Change a schedule |
| [deleteSchedule](#deleteschedule) | `DELETE /streams/{streamId}/schedules/{scheduleId}` | `streams:write` | Delete a schedule |
| [listInserts](#listinserts) | `GET /streams/{streamId}/inserts` | `streams:read` | Inserts of a stream |
| [createInsert](#createinsert) | `POST /streams/{streamId}/inserts` | `streams:write` | Play titles between others, such as jingles and ads |
| [updateInsert](#updateinsert) | `PATCH /streams/{streamId}/inserts/{insertId}` | `streams:write` | Change an insert |
| [deleteInsert](#deleteinsert) | `DELETE /streams/{streamId}/inserts/{insertId}` | `streams:write` | Delete an insert |
| [getHistory](#gethistory) | `GET /streams/{streamId}/history` | `streams:read` | What was on air, newest first |

## skipTrack

`POST /streams/{streamId}/autodj/skip` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

Fades out the running title of the AutoDJ and starts the next one. A skipped
title does not come back, also when a DJ takes over while it fades out.

**Body** (JSON, may be left out)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `playback_id` | uuid |  | Title that is meant, `track.playback_id` of the status; nothing happens if another one plays |

Without `playback_id` the title that plays when the request arrives is skipped.
Servers up to version 0.9.4 ignore the body and skip in any case; a program that
relies on it checks `server_version` of [getMe](system.md#getme).

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"playback_id":"7d4c1f0e-2b6a-4a19-9f0c-5f8a3f0f2c11"}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/autodj/skip"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `not_playing` | The AutoDJ is not playing a title |
| 409 | `changed` | The title that plays is not the one of `playback_id` |

## putDjOnAir

`POST /streams/{streamId}/dj/on-air` · permission `streams:control` (admin, manager, operator) · restricted keys: only their own streams

A DJ who connects waits until the running title ends. This puts the waiting DJ on air now.

**Body** (JSON, may be left out)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `dj_id` | uuid |  | DJ who is meant, `dj.id` of the status; nothing happens if another one holds the place |

Servers up to version 0.9.4 ignore the body.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"dj_id":"fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83"}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/dj/on-air"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 409 | `not_waiting` | No DJ is waiting; also when the DJ of `dj_id` is already on air |
| 409 | `changed` | Another DJ than the one of `dj_id` holds the place |

## listSchedules

`GET /streams/{streamId}/schedules` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

The schedules of a stream.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/schedules"
```

Answer `200`:

```json
{
  "items": [
    {
      "created_at": "2026-12-26T10:08:22.705789Z",
      "enabled": true,
      "end_time": "02:00",
      "from_date": "2027-01-01",
      "from_start": false,
      "id": "b272401a-6d62-4506-94fe-6a69d79b78aa",
      "name": "New Year",
      "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
      "priority": 80,
      "repeat": true,
      "start_time": "00:00",
      "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
      "to_date": "2027-01-01",
      "updated_at": "2026-12-26T10:08:22.705789Z",
      "weekdays": []
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## createSchedule

`POST /streams/{streamId}/schedules` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Plays a playlist during a time window instead of the base playlist.

- `start_time` and `end_time` come together; without both it is the whole day. An end before the start runs over midnight.
- `weekdays` are the days the window **starts** on, 1 = Monday.
- `from_date` and `to_date` limit it to a period.
- If several apply, the higher `priority` wins.
- The window takes over after the running title; `max_wait_seconds` of the stream limits how long it waits.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `playlist_id` | uuid | yes | Playlist the titles come from |
| `priority` | integer (0–100) |  | 0 to 100; the higher one wins |
| `enabled` | boolean |  | Whether it is in use |
| `weekdays` | array of integer (1–7) |  | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` |  | Start of the window, `HH:MM`, local time of the stream; `null` with `end_time` for all day |
| `end_time` | string or `null` |  | End of the window, not included |
| `from_date` | date or `null` |  | First day, included |
| `to_date` | date or `null` |  | Last day, included |
| `from_start` | boolean |  | A playlist in order starts at its beginning each time |
| `repeat` | boolean |  | A playlist in order starts over at its end; else it plays once |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "New Year", "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198", "from_date": "2027-01-01", "to_date": "2027-01-01", "start_time": "00:00", "end_time": "02:00", "priority": 80}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/schedules"
```

Answer `201`:

```json
{
  "created_at": "2026-12-26T10:08:22.705789Z",
  "enabled": true,
  "end_time": "02:00",
  "from_date": "2027-01-01",
  "from_start": false,
  "id": "b272401a-6d62-4506-94fe-6a69d79b78aa",
  "name": "New Year",
  "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
  "priority": 80,
  "repeat": true,
  "start_time": "00:00",
  "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "to_date": "2027-01-01",
  "updated_at": "2026-12-26T10:08:22.705789Z",
  "weekdays": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Only one of the two times, equal times, or `to_date` before `from_date` |
| 409 | `conflict` | The playlist cannot be used by this stream, or there are already 200 |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## updateSchedule

`PATCH /streams/{streamId}/schedules/{scheduleId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Changes the fields that are sent. `null` removes a limit, for example `"from_date": null`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `playlist_id` | uuid |  | A shared playlist or one of this stream |
| `priority` | integer (0–100) |  | The higher one wins |
| `enabled` | boolean |  | Whether it is in use |
| `weekdays` | array of integer (1–7) |  | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` |  | Local time of the stream as HH:MM; together with end_time, both null means all day |
| `end_time` | string or `null` |  | Excluded; before start_time runs over midnight |
| `from_date` | date or `null` |  | First day, included |
| `to_date` | date or `null` |  | Last day, included |
| `from_start` | boolean |  | A playlist in order starts at its beginning each time |
| `repeat` | boolean |  | A playlist in order starts over at its end; else it plays once |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"end_time": "03:00"}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/schedules/b272401a-6d62-4506-94fe-6a69d79b78aa"
```

Answer `200`:

```json
{
  "created_at": "2026-12-26T10:08:22.705789Z",
  "enabled": true,
  "end_time": "03:00",
  "from_date": "2027-01-01",
  "from_start": false,
  "id": "b272401a-6d62-4506-94fe-6a69d79b78aa",
  "name": "New Year",
  "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
  "priority": 80,
  "repeat": true,
  "start_time": "00:00",
  "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "to_date": "2027-01-01",
  "updated_at": "2026-12-26T10:08:22.729647Z",
  "weekdays": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | The playlist cannot be used by this stream |

## deleteSchedule

`DELETE /streams/{streamId}/schedules/{scheduleId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Deletes a schedule.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/schedules/b272401a-6d62-4506-94fe-6a69d79b78aa"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## listInserts

`GET /streams/{streamId}/inserts` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

The inserts of a stream.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/inserts"
```

Answer `200`:

```json
{
  "items": [
    {
      "at_minutes": [],
      "count": 1,
      "created_at": "2026-12-26T10:08:22.783515Z",
      "enabled": true,
      "end_time": null,
      "every_minutes": null,
      "every_songs": 3,
      "from_date": null,
      "id": "8e509154-816d-42c9-b8d5-370c303d3ffa",
      "name": "Station ident",
      "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
      "priority": 50,
      "start_time": null,
      "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
      "to_date": null,
      "updated_at": "2026-12-26T10:08:22.783515Z",
      "weekdays": []
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## createInsert

`POST /streams/{streamId}/inserts` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Puts titles of a playlist between the others. Give **exactly one** of:

- `every_minutes`: about every so many minutes
- `every_songs`: after so many music titles
- `at_minutes`: at these minutes of every hour, e.g. `[0, 30]`

An insert waits for the running title to end. `count` is how many titles one run plays. Time window and weekdays work as for schedules.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `playlist_id` | uuid | yes | Playlist the titles come from |
| `priority` | integer (0–100) |  | 0 to 100; the higher one wins |
| `enabled` | boolean |  | Whether it is in use |
| `weekdays` | array of integer (1–7) |  | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` |  | Start of the window, `HH:MM`, local time of the stream; `null` with `end_time` for all day |
| `end_time` | string or `null` |  | End of the window, not included |
| `from_date` | date or `null` |  | First day, included |
| `to_date` | date or `null` |  | Last day, included |
| `count` | integer (1–10) |  | Titles of one run |
| `every_minutes` | integer (1–1440) or `null` |  | Play about every so many minutes |
| `every_songs` | integer (1–1000) or `null` |  | Play after so many music titles |
| `at_minutes` | array of integer (0–59) |  | Play at these minutes of every hour |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Station ident", "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198", "every_songs": 3}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/inserts"
```

Answer `201`:

```json
{
  "at_minutes": [],
  "count": 1,
  "created_at": "2026-12-26T10:08:22.783515Z",
  "enabled": true,
  "end_time": null,
  "every_minutes": null,
  "every_songs": 3,
  "from_date": null,
  "id": "8e509154-816d-42c9-b8d5-370c303d3ffa",
  "name": "Station ident",
  "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
  "priority": 50,
  "start_time": null,
  "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "to_date": null,
  "updated_at": "2026-12-26T10:08:22.783515Z",
  "weekdays": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Not exactly one of the three rules, or a wrong time window |
| 409 | `conflict` | The playlist cannot be used by this stream, or there are already 200 |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## updateInsert

`PATCH /streams/{streamId}/inserts/{insertId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Changes the fields that are sent. The result must again have exactly one rule; to change the rule, set the old one to `null`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `playlist_id` | uuid |  | A shared playlist or one of this stream |
| `priority` | integer (0–100) |  | The higher one wins |
| `enabled` | boolean |  | Whether it is in use |
| `weekdays` | array of integer (1–7) |  | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` |  | Local time of the stream as HH:MM; together with end_time, both null means all day |
| `end_time` | string or `null` |  | Excluded; before start_time runs over midnight |
| `from_date` | date or `null` |  | First day, included |
| `to_date` | date or `null` |  | Last day, included |
| `count` | integer (1–10) |  | Titles of one run |
| `every_minutes` | integer (1–1440) or `null` |  | Play about every so many minutes |
| `every_songs` | integer (1–1000) or `null` |  | Titles of music in between |
| `at_minutes` | array of integer (0–59) |  | Fixed minutes of each hour |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"every_songs": 4}' \
  "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/inserts/8e509154-816d-42c9-b8d5-370c303d3ffa"
```

Answer `200`:

```json
{
  "at_minutes": [],
  "count": 1,
  "created_at": "2026-12-26T10:08:22.783515Z",
  "enabled": true,
  "end_time": null,
  "every_minutes": null,
  "every_songs": 4,
  "from_date": null,
  "id": "8e509154-816d-42c9-b8d5-370c303d3ffa",
  "name": "Station ident",
  "playlist_id": "221a7def-1a22-44e1-b48b-5a99ee0bf198",
  "priority": 50,
  "start_time": null,
  "stream_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
  "to_date": null,
  "updated_at": "2026-12-26T10:08:22.8066Z",
  "weekdays": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |

## deleteInsert

`DELETE /streams/{streamId}/inserts/{insertId}` · permission `streams:write` (admin, manager) · restricted keys: only their own streams

Deletes an insert.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/inserts/8e509154-816d-42c9-b8d5-370c303d3ffa"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## getHistory

`GET /streams/{streamId}/history` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

What was on air: titles of the AutoDJ, inserts and DJ programs, newest first. Use it for reports to rights holders; keep `history_retention_days` long enough for that.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `from` | time |  | Start of the period; 24 hours before `to` if left out |
| `to` | time |  | End of the period; now if left out |
| `limit` | integer (1–5000, default 500) |  | Most entries |
| `exclude_media_type` | list of `music`, `jingle`, `ad`, `other` |  | Media types to leave out, separated by commas, such as `jingle,ad` |

`limit` counts the entries that are listed. Entries without a media type, such
as DJ programs, are never left out. For music and DJ programs only, pass
`exclude_media_type=jingle,ad,other`. Servers up to version 0.9.4 ignore the
parameter and do not name a `media_type`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/history?limit=3&exclude_media_type=jingle,ad"
```

Answer `200` (lists shortened):

```json
{
  "items": [
    {
      "artist": "North",
      "dj_name": "",
      "id": 4,
      "media_id": "50dd7064-483b-4839-89b1-3cb9345e08d1",
      "media_type": "music",
      "played_ms": 70160,
      "source": "autodj",
      "started_at": "2026-12-26T10:08:37.910498Z",
      "title": "Daylight"
    },
    {
      "artist": "",
      "dj_name": "Anna K.",
      "id": 3,
      "media_id": null,
      "media_type": null,
      "played_ms": 4020,
      "source": "dj",
      "started_at": "2026-12-26T10:08:33.890498Z",
      "title": "Anna - Live"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## Objects

Fields of the answers on this page.

### Schedule

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `stream_id` | uuid | Stream it belongs to |
| `name` | string | Name |
| `playlist_id` | uuid | Playlist the titles come from |
| `priority` | integer | 0 to 100; the higher one wins |
| `enabled` | boolean | Whether it is in use |
| `weekdays` | array of integer | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` | Start of the window, `HH:MM`, local time of the stream; `null` with `end_time` for all day |
| `end_time` | string or `null` | End of the window, not included |
| `from_date` | date or `null` | First day, included |
| `to_date` | date or `null` | Last day, included |
| `from_start` | boolean | A playlist in order starts at its beginning each time |
| `repeat` | boolean | A playlist in order starts over at its end; else it plays once |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

### Insert

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `stream_id` | uuid | Stream it belongs to |
| `name` | string | Name |
| `playlist_id` | uuid | Playlist the titles come from |
| `priority` | integer | 0 to 100; the higher one wins |
| `enabled` | boolean | Whether it is in use |
| `weekdays` | array of integer | Days the window starts on, 1 = Monday; empty means every day |
| `start_time` | string or `null` | Start of the window, `HH:MM`, local time of the stream; `null` with `end_time` for all day |
| `end_time` | string or `null` | End of the window, not included |
| `from_date` | date or `null` | First day, included |
| `to_date` | date or `null` | Last day, included |
| `count` | integer | Titles of one run |
| `every_minutes` | integer or `null` | Play about every so many minutes |
| `every_songs` | integer or `null` | Play after so many music titles |
| `at_minutes` | array of integer | Play at these minutes of every hour |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

### HistoryEntry

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | integer | Identifier |
| `media_id` | uuid or `null` | Title of the library; `null` for DJ programs. The ID stays when the title is deleted for good |
| `media_type` | `music` \| `jingle` \| `ad` \| `other` or `null` | Type the title had when it was on air; `null` for DJ programs and for older entries of titles that were already gone |
| `source` | `autodj` \| `insert` \| `dj` | `autodj`, `insert` or `dj` |
| `artist` | string | Artist |
| `title` | string | Title |
| `dj_name` | string | Name of the DJ, for `dj` entries |
| `started_at` | time | When it went on air |
| `played_ms` | integer | How long it was on air |

---

[Back to the API overview](README.md)
