# Titles, rotation and categories

The library. A title is one audio file with its data. New titles are analysed in the background (length, silence, loudness) before they can be played.

**Rotation** says how often the AutoDJ plays a music title: each day of a title has the level `low`, `medium` or `high`. Days without a plan are `low`. The higher the level, the sooner it may be repeated and the likelier it is drawn, see [configuration](../configuration.md#rotation).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listMedia](#listmedia) | `GET /media` | `media:read` | Search titles |
| [uploadMedia](#uploadmedia) | `POST /media` | `media:write` | Upload a title; the body is the file |
| [getMedia](#getmedia) | `GET /media/{mediaId}` | `media:read` | One title |
| [updateMedia](#updatemedia) | `PATCH /media/{mediaId}` | `media:write` | Change the data of a title; the file stays as it is |
| [replaceMediaFile](#replacemediafile) | `PUT /media/{mediaId}/file` | `media:write` | Replace the audio file of a title; the body is the new file |
| [deleteMedia](#deletemedia) | `DELETE /media/{mediaId}` | `media:write` | Remove a title |
| [restoreMedia](#restoremedia) | `POST /media/{mediaId}/restore` | `media:write` | Take back a removed title |
| [getRotation](#getrotation) | `GET /media/{mediaId}/rotation` | `media:read` | Rotation plan of a title |
| [setRotation](#setrotation) | `PUT /media/{mediaId}/rotation` | `media:write` | Replace the plan from a day on |
| [setRotationDay](#setrotationday) | `PUT /media/{mediaId}/rotation/{date}` | `media:write` | Set the level of one day |
| [setRotationBulk](#setrotationbulk) | `POST /media/rotation` | `media:write` | Set the rotation plan of many titles |
| [listCategories](#listcategories) | `GET /categories` | `media:read` | All categories |
| [createCategory](#createcategory) | `POST /categories` | `media:write` | Create a category |
| [updateCategory](#updatecategory) | `PATCH /categories/{categoryId}` | `media:write` | Rename a category |
| [deleteCategory](#deletecategory) | `DELETE /categories/{categoryId}` | `media:write` | Delete a category; titles stay, the default category cannot be deleted |
| [assignCategory](#assigncategory) | `POST /categories/{categoryId}/media` | `media:write` | Add and remove titles of a category |

## listMedia

`GET /media` · permission `media:read` (admin, manager, operator, viewer) · restricted keys: yes

Searches the library. `total` counts all matches and `total_duration_ms` adds up their `duration_ms`, without cuts and crossfades; page through them with `limit` and `offset`. For the running time of some categories, ask with `category_ids`, `state=ready` and `limit=1`.

Titles are sorted by artist and then title; `sort=title` is the other way round. `sort=created_at&order=desc` lists the newest first. `sort=duration` uses `duration_ms`, which can be 0 for a title that was not analysed yet.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `q` | string (max 200 chars) |  | Text in title, artist, album, path or original file name, ignoring case |
| `type` | `music` \| `jingle` \| `ad` \| `other` |  | Only this type |
| `state` | `pending` \| `ready` \| `needs_info` \| `failed` \| `missing` \| `removed` |  | Only this state; without it removed titles are left out |
| `category_id` | uuid |  | Only titles of this category |
| `category_ids` | up to 100 uuids, separated by commas |  | Only titles in any of these categories, each once |
| `without_artist` | boolean |  | Only titles without an artist |
| `sort` | `artist` \| `title` \| `created_at` \| `duration` |  | What the titles are sorted by, `artist` if left out |
| `order` | `asc` \| `desc` |  | Direction, `asc` if left out |
| `limit` | integer (1–500, default 100) |  | Titles per page |
| `offset` | integer (0–, default 0) |  | Titles to skip |

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/media?limit=2&type=music"
```

Answer `200`:

```json
{
  "items": [
    {
      "album": "",
      "artist": "North",
      "audio_end_ms": 90000,
      "audio_start_ms": 0,
      "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
      "created_at": "2026-12-26T10:08:17.054075Z",
      "duration_ms": 90000,
      "end_cut_ms": null,
      "error": "",
      "genre": "",
      "id": "50dd7064-483b-4839-89b1-3cb9345e08d1",
      "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
      "loudness_lufs": -14.899999618530273,
      "missing_fields": [],
      "original_name": "North - Daylight.wav",
      "path": "50dd7064-483b-4839-89b1-3cb9345e08d1.wav",
      "peak_db": -11.199999809265137,
      "rotation_level": "low",
      "size": 7938044,
      "start_cut_ms": null,
      "state": "ready",
      "title": "Daylight",
      "type": "music",
      "updated_at": "2026-12-26T10:08:18.185992Z",
      "year": null
    },
    {
      "album": "",
      "artist": "The Waves",
      "audio_end_ms": 90000,
      "audio_start_ms": 0,
      "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
      "created_at": "2026-12-26T10:08:12.62119Z",
      "duration_ms": 90000,
      "end_cut_ms": null,
      "error": "",
      "genre": "",
      "id": "358dade1-590a-494f-baf5-8831b07c6ac2",
      "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
      "loudness_lufs": -15,
      "missing_fields": [],
      "original_name": "The Waves - Blue Hour.wav",
      "path": "358dade1-590a-494f-baf5-8831b07c6ac2.wav",
      "peak_db": -11.199999809265137,
      "rotation_level": "low",
      "size": 7938044,
      "start_cut_ms": null,
      "state": "ready",
      "title": "Blue Hour",
      "type": "music",
      "updated_at": "2026-12-26T10:08:13.593272Z",
      "year": null
    }
  ],
  "total": 3,
  "total_duration_ms": 193000
}
```

## uploadMedia

`POST /media` · permission `media:write` (admin, manager) · restricted keys: no

Uploads one file; the request body is the file itself, not a form. Data comes from the tags of the file, or from a name like `Artist - Title.ext`.

The title starts as `pending` and becomes `ready` after the analysis, or `needs_info` if no artist is known (music and others need one before they are played).

Rules:

- `Content-Type` is `application/octet-stream` or `audio/…`, and `Content-Length` is required (`curl -T` sends it).
- Files up to `max_upload_mb`.
- The same audio is stored once: it is refused as `duplicate` even with other tags. `details.media_id` names the existing title. If the file of that title is gone, the upload restores it.
- With `category_ids` the title goes into exactly these categories. Without it, new music goes into the default category. A restored title keeps its categories.
- Music outside the default category plays through the default playlist only if that playlist also holds one of its categories. Otherwise it needs another playlist with the title or one of its categories.
- Changing the type of a title to `music` later, without `category_ids`, adds the default category.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `filename` | string (max 255 chars) | yes | Name of the file with its extension |
| `type` | `music` \| `jingle` \| `ad` \| `other` |  | Type of the title, `music` if left out |
| `location_id` | uuid |  | Storage location; the one with the most free space if left out |
| `category_ids` | up to 100 uuids, separated by commas |  | Categories of the title, instead of the default category |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST -H 'Content-Type: application/octet-stream' \
  -T "Bakery - Spot.wav" \
  "$API/media?filename=Bakery%20-%20Spot.wav&type=ad"
```

Answer `201`:

```json
{
  "album": "",
  "artist": "Bakery",
  "audio_end_ms": null,
  "audio_start_ms": null,
  "category_ids": [],
  "created_at": "2026-12-26T10:08:18.125592Z",
  "duration_ms": 8000,
  "end_cut_ms": null,
  "error": "",
  "genre": "",
  "id": "2f07c0c2-67db-46d7-8e0b-2e54af5640b7",
  "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "loudness_lufs": null,
  "missing_fields": [],
  "original_name": "Bakery - Spot.wav",
  "path": "2f07c0c2-67db-46d7-8e0b-2e54af5640b7.wav",
  "peak_db": null,
  "rotation_level": "low",
  "size": 705644,
  "start_cut_ms": null,
  "state": "pending",
  "title": "Spot",
  "type": "ad",
  "updated_at": "2026-12-26T10:08:18.125592Z",
  "year": null
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | `filename` is missing, the transfer broke off, or `category_ids` is malformed or names an unknown category (`details.field`) |
| 409 | `duplicate` | The library already has this audio |
| 409 | `location_unavailable` | No storage location is reachable, or the given one is not |
| 409 | `no_location` | No storage location is configured |
| 411 | `length_required` | No `Content-Length` |
| 413 | `too_large` | Larger than `max_upload_mb` |
| 415 | `unsupported_format` | Not an audio file the server reads |
| 503 | `busy` | Too many uploads at once, or a storage location is being changed; try again |
| 507 | `no_space` | No location has room beyond its reserve |

## getMedia

`GET /media/{mediaId}` · permission `media:read` (admin, manager, operator, viewer) · restricted keys: yes

One title.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/media/358dade1-590a-494f-baf5-8831b07c6ac2"
```

Answer `200`:

```json
{
  "album": "",
  "artist": "The Waves",
  "audio_end_ms": 90000,
  "audio_start_ms": 0,
  "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
  "created_at": "2026-12-26T10:08:12.62119Z",
  "duration_ms": 90000,
  "end_cut_ms": null,
  "error": "",
  "genre": "",
  "id": "358dade1-590a-494f-baf5-8831b07c6ac2",
  "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "loudness_lufs": -15,
  "missing_fields": [],
  "original_name": "The Waves - Blue Hour.wav",
  "path": "358dade1-590a-494f-baf5-8831b07c6ac2.wav",
  "peak_db": -11.199999809265137,
  "rotation_level": "low",
  "size": 7938044,
  "start_cut_ms": null,
  "state": "ready",
  "title": "Blue Hour",
  "type": "music",
  "updated_at": "2026-12-26T10:08:13.593272Z",
  "year": null
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## updateMedia

`PATCH /media/{mediaId}` · permission `media:write` (admin, manager) · restricted keys: no

Changes only the fields that are sent; the file is not rewritten. Filling in the artist of a `needs_info` title makes it `ready`. `category_ids` replaces all categories of the title. `start_cut_ms` and `end_cut_ms` cut off the beginning or end when playing; `null` goes back to the detected positions.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `title` | string (max 500 chars) |  | Title |
| `artist` | string (max 500 chars) |  | Artist |
| `album` | string (max 500 chars) |  | Album |
| `genre` | string (max 100 chars) |  | Genre |
| `year` | integer (1–9999) or `null` |  | Year of release |
| `type` | `music` \| `jingle` \| `ad` \| `other` |  | Type of title: `music`, `jingle`, `ad` or `other` |
| `start_cut_ms` | integer (0–86400000) or `null` |  | Position set by hand where playing starts |
| `end_cut_ms` | integer (1–86400000) or `null` |  | Position set by hand where playing ends |
| `category_ids` | array of uuid |  | Categories |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"title": "Blue Hour", "artist": "The Waves", "album": "Coast", "year": 2024, "start_cut_ms": 500}' \
  "$API/media/358dade1-590a-494f-baf5-8831b07c6ac2"
```

Answer `200`:

```json
{
  "album": "Coast",
  "artist": "The Waves",
  "audio_end_ms": 90000,
  "audio_start_ms": 0,
  "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
  "created_at": "2026-12-26T10:08:12.62119Z",
  "duration_ms": 90000,
  "end_cut_ms": null,
  "error": "",
  "genre": "",
  "id": "358dade1-590a-494f-baf5-8831b07c6ac2",
  "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "loudness_lufs": -15,
  "missing_fields": [],
  "original_name": "The Waves - Blue Hour.wav",
  "path": "358dade1-590a-494f-baf5-8831b07c6ac2.wav",
  "peak_db": -11.199999809265137,
  "rotation_level": "low",
  "size": 7938044,
  "start_cut_ms": 500,
  "state": "ready",
  "title": "Blue Hour",
  "type": "music",
  "updated_at": "2026-12-26T10:08:20.019755Z",
  "year": 2024
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | The cuts leave nothing of the title, or lie beyond its end |
| 404 | `not_found` | No such entry |

## replaceMediaFile

`PUT /media/{mediaId}/file` · permission `media:write` (admin, manager) · restricted keys: no

Puts a new file behind an existing title, for example a better rip. The title keeps its ID, texts, categories, playlists, rotation plan and history.

The new file is stored and analysed **before** anything changes: until then the old one plays, and after an error nothing has changed. The answer comes after the analysis, which can take minutes for a long file, so give your HTTP client time. `start_cut_ms` and `end_cut_ms` are cleared and the old file is deleted. A title that is on air plays to its end.

The same rules for the body apply as for `uploadMedia`.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `filename` | string (max 255 chars) | yes | Name of the new file with its extension |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/octet-stream' \
  -T "The Waves - Low Tide (remaster).wav" \
  "$API/media/3bde58b9-6a8f-4727-b747-9128147aeee1/file?filename=The+Waves+-+Low+Tide+%28remaster%29.wav"
```

Answer `200`:

```json
{
  "album": "",
  "artist": "The Waves",
  "audio_end_ms": 95000,
  "audio_start_ms": 0,
  "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
  "created_at": "2026-12-26T10:08:14.877901Z",
  "duration_ms": 95000,
  "end_cut_ms": null,
  "error": "",
  "genre": "",
  "id": "3bde58b9-6a8f-4727-b747-9128147aeee1",
  "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "loudness_lufs": -14.600000381469727,
  "missing_fields": [],
  "original_name": "The Waves - Low Tide (remaster).wav",
  "path": "3bde58b9-6a8f-4727-b747-9128147aeee1~1.wav",
  "peak_db": -11.199999809265137,
  "rotation_level": "low",
  "size": 8379044,
  "start_cut_ms": null,
  "state": "ready",
  "title": "Low Tide",
  "type": "music",
  "updated_at": "2026-12-26T10:08:22.403754Z",
  "year": null
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | The title is removed: restore it first |
| 409 | `duplicate` | Another title has this audio |
| 409 | `location_unavailable` | No storage location is reachable |
| 411 | `length_required` | No `Content-Length` |
| 413 | `too_large` | Larger than `max_upload_mb` |
| 415 | `unsupported_format` | Not an audio file, or it cannot be analysed |
| 503 | `busy` | Too many uploads at once, or a storage location is being changed |
| 507 | `no_space` | No room for the new file beside the old one |

## deleteMedia

`DELETE /media/{mediaId}` · permission `media:write` (admin, manager) · restricted keys: no

Without `delete_file` the title gets the state `removed`: it is not played, but file and entry stay, so the same recording is not imported again and `restoreMedia` can take it back.

With `delete_file=true` file and entry are deleted for good.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `delete_file` | boolean |  | Delete the file and the entry for good |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/media/2f07c0c2-67db-46d7-8e0b-2e54af5640b7"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `location_unavailable` | The file cannot be deleted because its location is not reachable |

## restoreMedia

`POST /media/{mediaId}/restore` · permission `media:write` (admin, manager) · restricted keys: no

Takes back a removed title.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/media/2f07c0c2-67db-46d7-8e0b-2e54af5640b7/restore"
```

Answer `200`:

```json
{
  "album": "",
  "artist": "Bakery",
  "audio_end_ms": 8000,
  "audio_start_ms": 0,
  "category_ids": [],
  "created_at": "2026-12-26T10:08:18.125592Z",
  "duration_ms": 8000,
  "end_cut_ms": null,
  "error": "",
  "genre": "",
  "id": "2f07c0c2-67db-46d7-8e0b-2e54af5640b7",
  "location_id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "loudness_lufs": -14.800000190734863,
  "missing_fields": [],
  "original_name": "Bakery - Spot.wav",
  "path": "2f07c0c2-67db-46d7-8e0b-2e54af5640b7.wav",
  "peak_db": -11.199999809265137,
  "rotation_level": "low",
  "size": 705644,
  "start_cut_ms": null,
  "state": "ready",
  "title": "Spot",
  "type": "ad",
  "updated_at": "2026-12-26T10:08:22.442406Z",
  "year": null
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | The title is not removed |

## getRotation

`GET /media/{mediaId}/rotation` · permission `media:read` (admin, manager, operator, viewer) · restricted keys: yes

The level of today (UTC) and the coming days that are not `low`.

Every title names the level of today as `rotation_level`, so a list needs no
request per title. The AutoDJ takes the day in the time zone of the stream:
around midnight it may already, or still, follow the plan of the neighbouring
day. A level that changes with the day does not change `updated_at` of a title.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/media/358dade1-590a-494f-baf5-8831b07c6ac2/rotation"
```

Answer `200`:

```json
{
  "level": "high",
  "ranges": [
    {
      "from": "2026-12-26",
      "level": "high",
      "to": "2027-01-08"
    },
    {
      "from": "2027-01-09",
      "level": "medium",
      "to": "2027-02-07"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## setRotation

`PUT /media/{mediaId}/rotation` · permission `media:write` (admin, manager) · restricted keys: no

Writes a plan from `start_date` (today if left out) on. The segments follow one after the other; after the last one the title is `low` again. Plans from that day on are replaced, earlier days stay.

The example: two weeks `high`, then four weeks `medium`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `start_date` | date |  | Today (UTC) if absent |
| `segments` | array of `RotationSegment` object | yes | One after the other; after the last one the title is low again |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d '{"segments": [{"days": 14, "level": "high"}, {"days": 30, "level": "medium"}]}' \
  "$API/media/358dade1-590a-494f-baf5-8831b07c6ac2/rotation"
```

Answer `200`:

```json
{
  "level": "high",
  "ranges": [
    {
      "from": "2026-12-26",
      "level": "high",
      "to": "2027-01-08"
    },
    {
      "from": "2027-01-09",
      "level": "medium",
      "to": "2027-02-07"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |

## setRotationDay

`PUT /media/{mediaId}/rotation/{date}` · permission `media:write` (admin, manager) · restricted keys: no

Sets the level of a single day (`{date}` as `YYYY-MM-DD`) and leaves the others as they are.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `level` | `low` \| `medium` \| `high` | yes | Level of that day |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d '{"level": "low"}' \
  "$API/media/358dade1-590a-494f-baf5-8831b07c6ac2/rotation/2027-01-20"
```

Answer `200` (lists shortened):

```json
{
  "level": "high",
  "ranges": [
    {
      "from": "2026-12-26",
      "level": "high",
      "to": "2027-01-08"
    },
    {
      "from": "2027-01-09",
      "level": "medium",
      "to": "2027-01-19"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |

## setRotationBulk

`POST /media/rotation` · permission `media:write` (admin, manager) · restricted keys: no

Like `setRotation` for many titles at once, for example for all new releases of a week.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `media_ids` | array of uuid | yes | Titles to change |
| `start_date` | date |  | First day of the plan; today (UTC) if left out |
| `segments` | array of `RotationSegment` object | yes | Periods one after the other, each with `days` and `level` |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"media_ids": ["3bde58b9-6a8f-4727-b747-9128147aeee1", "50dd7064-483b-4839-89b1-3cb9345e08d1"], "segments": [{"days": 7, "level": "medium"}]}' \
  "$API/media/rotation"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Unknown title; `details.media_id` names it |

## listCategories

`GET /categories` · permission `media:read` (admin, manager, operator, viewer) · restricted keys: yes

All categories with the number of titles.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/categories"
```

Answer `200`:

```json
{
  "items": [
    {
      "id": "628ece52-7bd8-4ee1-badf-29f16744f69b",
      "is_default": true,
      "media_count": 0,
      "name": "Default"
    },
    {
      "id": "c47849ce-86aa-4b06-b5e0-0bd315d84cfb",
      "is_default": false,
      "media_count": 0,
      "name": "Morning"
    }
  ]
}
```

## createCategory

`POST /categories` · permission `media:write` (admin, manager) · restricted keys: no

Creates a category. Titles can be in several. New music goes into the default category by itself, unless an upload names other categories.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Morning"}' \
  "$API/categories"
```

Answer `201`:

```json
{
  "id": "c47849ce-86aa-4b06-b5e0-0bd315d84cfb",
  "is_default": false,
  "media_count": 0,
  "name": "Morning"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 409 | `conflict` | The name is taken |

## updateCategory

`PATCH /categories/{categoryId}` · permission `media:write` (admin, manager) · restricted keys: no

Renames a category.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"name": "Morning show"}' \
  "$API/categories/c47849ce-86aa-4b06-b5e0-0bd315d84cfb"
```

Answer `200`:

```json
{
  "id": "c47849ce-86aa-4b06-b5e0-0bd315d84cfb",
  "is_default": false,
  "media_count": 0,
  "name": "Morning show"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | The name is taken |

## deleteCategory

`DELETE /categories/{categoryId}` · permission `media:write` (admin, manager) · restricted keys: no

Deletes a category. Its titles stay in the library.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/categories/c47849ce-86aa-4b06-b5e0-0bd315d84cfb"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | It is the default category |

## assignCategory

`POST /categories/{categoryId}/media` · permission `media:write` (admin, manager) · restricted keys: no

Adds titles to a category and takes others out of it, in one call.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `add` | array of uuid |  | Titles to add |
| `remove` | array of uuid |  | Titles to take out |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"add": ["358dade1-590a-494f-baf5-8831b07c6ac2", "3bde58b9-6a8f-4727-b747-9128147aeee1"]}' \
  "$API/categories/c47849ce-86aa-4b06-b5e0-0bd315d84cfb/media"
```

Answer `200`:

```json
{
  "id": "c47849ce-86aa-4b06-b5e0-0bd315d84cfb",
  "is_default": false,
  "media_count": 2,
  "name": "Morning show"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 400 | `validation_failed` | Unknown title in `add` |

## Objects

Fields of the answers on this page.

### Media

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `location_id` | uuid | Storage location the file is in |
| `path` | string | Path of the file inside its storage location |
| `original_name` | string | Name the file was uploaded or imported with |
| `missing_fields` | array of `artist` | Fields to fill in before the title can be played |
| `size` | integer | Size of the file in bytes |
| `type` | `music` \| `jingle` \| `ad` \| `other` | Type of title: `music`, `jingle`, `ad` or `other` |
| `state` | `pending` \| `ready` \| `needs_info` \| `failed` \| `missing` \| `removed` | `pending` (waiting for analysis), `ready`, `needs_info` (artist missing), `failed`, `missing` (file gone) or `removed` |
| `title` | string | Title |
| `artist` | string | Artist |
| `album` | string | Album |
| `genre` | string | Genre |
| `year` | integer or `null` | Year of release |
| `duration_ms` | integer | Length of the file |
| `start_cut_ms` | integer or `null` | Position set by hand where playing starts |
| `end_cut_ms` | integer or `null` | Position set by hand where playing ends |
| `audio_start_ms` | integer or `null` | Where sound begins, found by the analysis |
| `audio_end_ms` | integer or `null` | Where sound ends |
| `loudness_lufs` | number or `null` | Measured loudness, used to even out titles |
| `peak_db` | number or `null` | Highest peak of the file |
| `rotation_level` | `low` \| `medium` \| `high` | Level of the rotation plan today (UTC), `low` without one, see [getRotation](#getrotation). Only music follows it |
| `error` | string | Why the analysis failed |
| `category_ids` | array of uuid | Categories |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

### Rotation

| Field | Type | Meaning |
| --- | --- | --- |
| `level` | `low` \| `medium` \| `high` | Level today (UTC) |
| `ranges` | array of `RotationRange` object | Days that are not low, from today on |

### Category

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `media_count` | integer | Number of titles in the category |
| `is_default` | boolean | New music goes into this category |

---

[Back to the API overview](README.md)
