# Playlists

A playlist is either a list of titles (`tracks`) or all titles of some categories (`categories`). It is shared by all streams or belongs to one.

Every playlist has `playable_count` and `playable_duration_ms`: the `ready` titles it can play and their `duration_ms` added up, without cuts and crossfades. A list of titles counts every entry, a playlist of categories each title once.

Both values are computed in the background, so a request never waits for them. `playable_state` says whether they are up to date:

- `current`: nothing changed since they were computed.
- `updating`: something changed and they are being computed again. The values from before are still told, `null` if there are none yet, as right after a playlist is created. Ask again shortly. The values may stay the same; while many titles are imported, the state can remain `updating` as they change.

The **default playlist** holds the default category. It plays on every stream that has the AutoDJ on and no base playlist of its own, so new music is on air without further setup. A title uploaded with `category_ids` which leave out the default category is only part of it if it also holds one of those categories. It cannot be deleted.

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listPlaylists](#listplaylists) | `GET /playlists` | `playlists:read` | Playlists |
| [createPlaylist](#createplaylist) | `POST /playlists` | `playlists:write` | Create a playlist |
| [getPlaylist](#getplaylist) | `GET /playlists/{playlistId}` | `playlists:read` | One playlist with its entries |
| [updatePlaylist](#updateplaylist) | `PATCH /playlists/{playlistId}` | `playlists:write` | Change a playlist |
| [deletePlaylist](#deleteplaylist) | `DELETE /playlists/{playlistId}` | `playlists:write` | Delete a playlist; the default playlist cannot be deleted |
| [replacePlaylistItems](#replaceplaylistitems) | `PUT /playlists/{playlistId}/items` | `playlists:write` | Replace all entries |
| [addPlaylistItems](#addplaylistitems) | `POST /playlists/{playlistId}/items` | `playlists:write` | Insert titles |
| [removePlaylistItem](#removeplaylistitem) | `DELETE /playlists/{playlistId}/items/{itemId}` | `playlists:write` | Remove one entry |

## listPlaylists

`GET /playlists` · permission `playlists:read` (admin, manager, operator, viewer) · restricted keys: yes, shared playlists and those of their streams

Playlists, sorted by name, without their entries.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `stream_id` | uuid |  | Only playlists this stream can use |

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/playlists"
```

Answer `200`:

```json
{
  "items": [
    {
      "category_ids": [],
      "created_at": "2026-12-26T10:08:22.446834Z",
      "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
      "is_default": false,
      "item_count": 0,
      "kind": "tracks",
      "name": "Daytime",
      "playable_count": 0,
      "playable_duration_ms": 0,
      "playable_state": "current",
      "shuffle": false,
      "stream_id": null,
      "updated_at": "2026-12-26T10:08:22.446834Z"
    },
    {
      "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b"],
      "created_at": "2026-12-26T10:08:06.892196Z",
      "id": "ea709264-3174-431f-853f-630f548455aa",
      "is_default": true,
      "item_count": 0,
      "kind": "categories",
      "name": "Default",
      "playable_count": 2,
      "playable_duration_ms": 185000,
      "playable_state": "current",
      "shuffle": true,
      "stream_id": null,
      "updated_at": "2026-12-26T10:08:06.892196Z"
    }
  ]
}
```

## createPlaylist

`POST /playlists` · permission `playlists:write` (admin, manager) · restricted keys: yes, only for their streams

Creates a playlist. For kind `tracks` send `media_ids`; for kind `categories` send `category_ids`, it is always shuffled.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `kind` | `tracks` \| `categories` | yes | `tracks` (a list of titles) or `categories` (every title of some categories) |
| `stream_id` | uuid or `null` |  | Stream the playlist belongs to; leave out for a shared one |
| `shuffle` | boolean (default false) |  | Random order instead of the order of the list |
| `media_ids` | array of uuid |  | Titles of a playlist of kind `tracks`, in order |
| `category_ids` | array of uuid |  | Categories of a playlist of kind `categories` |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Daytime", "kind": "tracks"}' \
  "$API/playlists"
```

Answer `201`:

```json
{
  "category_ids": [],
  "created_at": "2026-12-26T10:08:22.446834Z",
  "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "is_default": false,
  "item_count": 0,
  "items": [],
  "kind": "tracks",
  "name": "Daytime",
  "playable_count": null,
  "playable_duration_ms": null,
  "playable_state": "updating",
  "shuffle": false,
  "stream_id": null,
  "updated_at": "2026-12-26T10:08:22.446834Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Fields of the other kind, or an unknown title |
| 404 | `not_found` | A restricted key names a stream it does not see |
| 403 | `forbidden` | A restricted key creates a shared playlist |

## getPlaylist

`GET /playlists/{playlistId}` · permission `playlists:read` (admin, manager, operator, viewer) · restricted keys: yes, shared playlists and those of their streams

One playlist with its entries.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/playlists/72294686-b785-4e4b-a297-82e9f98d6c33"
```

Answer `200` (lists shortened):

```json
{
  "category_ids": [],
  "created_at": "2026-12-26T10:08:22.446834Z",
  "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "is_default": false,
  "item_count": 4,
  "items": [
    {
      "id": "5fac1b07-a13b-4b0e-9b3d-f8d35c711d2c",
      "media": {
        "album": "Coast",
        "artist": "The Waves",
        "audio_end_ms": 90000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    },
    {
      "id": "f9f4e80a-15a2-4362-99c9-6179e6d33b5d",
      "media": {
        "album": "",
        "artist": "The Waves",
        "audio_end_ms": 95000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    }
  ],
  "kind": "tracks",
  "name": "Daytime mix",
  "playable_count": 4,
  "playable_duration_ms": 340000,
  "playable_state": "current",
  "shuffle": false,
  "stream_id": null,
  "updated_at": "2026-12-26T10:08:22.479817Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## updatePlaylist

`PATCH /playlists/{playlistId}` · permission `playlists:write` (admin, manager) · restricted keys: yes, only playlists of their streams

Changes name, order, owner or categories. The entries of a `tracks` playlist are changed with the operations below.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `shuffle` | boolean |  | Random order instead of the order of the list |
| `stream_id` | uuid or `null` |  | New owner; `null` makes it shared |
| `category_ids` | array of uuid |  | Categories |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"name": "Daytime mix"}' \
  "$API/playlists/72294686-b785-4e4b-a297-82e9f98d6c33"
```

Answer `200`:

```json
{
  "category_ids": [],
  "created_at": "2026-12-26T10:08:22.446834Z",
  "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "is_default": false,
  "item_count": 0,
  "items": [],
  "kind": "tracks",
  "name": "Daytime mix",
  "playable_count": 0,
  "playable_duration_ms": 0,
  "playable_state": "current",
  "shuffle": false,
  "stream_id": null,
  "updated_at": "2026-12-26T10:08:22.457763Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | Another stream uses the playlist, or the change is not allowed for the default playlist |

## deletePlaylist

`DELETE /playlists/{playlistId}` · permission `playlists:write` (admin, manager) · restricted keys: yes, only playlists of their streams

Deletes a playlist. Titles stay.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/playlists/f657f6c8-59e0-4a94-acb2-546d720f20b9"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | It is the default playlist, or a stream uses it as base playlist or in a schedule or insert |

## replacePlaylistItems

`PUT /playlists/{playlistId}/items` · permission `playlists:write` (admin, manager) · restricted keys: yes, only playlists of their streams

Sets the whole list anew with `media_ids`, or only changes the order with `item_ids`. Send exactly one of the two.

With `item_ids` the entries keep their `id`, and the AutoDJ continues after the entry it played last, at its new place. While a schedule without `repeat` is running, reordering can make titles of that run play twice or not at all. A list of more than 3000 entries cannot be reordered.

With `updated_at` the change only happens if the playlist is still as read. Send the text back exactly as the server gave it: a JavaScript `Date` loses digits. Removing an entry and `updatePlaylist` change `updated_at` too, so read the playlist again after them. Removing a title from the library takes it out of playlists without changing `updated_at`: an old list of `item_ids` is then refused with `409`, and `media_ids` which still name that title with `400`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `media_ids` | array of uuid |  | Titles in their new order; a title may appear more than once |
| `item_ids` | array of uuid |  | `id` of every entry once, in the new order |
| `updated_at` | time |  | `updated_at` of the playlist as last read |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d '{"media_ids": ["358dade1-590a-494f-baf5-8831b07c6ac2", "3bde58b9-6a8f-4727-b747-9128147aeee1"]}' \
  "$API/playlists/72294686-b785-4e4b-a297-82e9f98d6c33/items"
```

Answer `200`:

```json
{
  "category_ids": [],
  "created_at": "2026-12-26T10:08:22.446834Z",
  "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "is_default": false,
  "item_count": 2,
  "items": [
    {
      "id": "5fac1b07-a13b-4b0e-9b3d-f8d35c711d2c",
      "media": {
        "album": "Coast",
        "artist": "The Waves",
        "audio_end_ms": 90000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    },
    {
      "id": "f9f4e80a-15a2-4362-99c9-6179e6d33b5d",
      "media": {
        "album": "",
        "artist": "The Waves",
        "audio_end_ms": 95000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    }
  ],
  "kind": "tracks",
  "name": "Daytime mix",
  "playable_count": 0,
  "playable_duration_ms": 0,
  "playable_state": "updating",
  "shuffle": false,
  "stream_id": null,
  "updated_at": "2026-12-26T10:08:22.471123Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A playlist of kind `categories`, an unknown title, both or none of `media_ids` and `item_ids`, or an entry named twice |
| 404 | `not_found` | No such playlist |
| 409 | `conflict` | `updated_at` is outdated, or `item_ids` does not name exactly the entries of the playlist |

## addPlaylistItems

`POST /playlists/{playlistId}/items` · permission `playlists:write` (admin, manager) · restricted keys: yes, only playlists of their streams

Inserts titles before position `at` (0 is the start), or at the end.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `media_ids` | array of uuid | yes | Titles to insert |
| `at` | integer (0–) |  | Index before which to insert; end if absent |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"media_ids": ["50dd7064-483b-4839-89b1-3cb9345e08d1", "f6ccdd82-f6cf-45ed-93da-a4e1516a28fd"]}' \
  "$API/playlists/72294686-b785-4e4b-a297-82e9f98d6c33/items"
```

Answer `200` (lists shortened):

```json
{
  "category_ids": [],
  "created_at": "2026-12-26T10:08:22.446834Z",
  "id": "72294686-b785-4e4b-a297-82e9f98d6c33",
  "is_default": false,
  "item_count": 4,
  "items": [
    {
      "id": "5fac1b07-a13b-4b0e-9b3d-f8d35c711d2c",
      "media": {
        "album": "Coast",
        "artist": "The Waves",
        "audio_end_ms": 90000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    },
    {
      "id": "f9f4e80a-15a2-4362-99c9-6179e6d33b5d",
      "media": {
        "album": "",
        "artist": "The Waves",
        "audio_end_ms": 95000,
        "audio_start_ms": 0,
        "category_ids": ["628ece52-7bd8-4ee1-badf-29f16744f69b", "c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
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
    }
  ],
  "kind": "tracks",
  "name": "Daytime mix",
  "playable_count": 2,
  "playable_duration_ms": 185000,
  "playable_state": "updating",
  "shuffle": false,
  "stream_id": null,
  "updated_at": "2026-12-26T10:08:22.479817Z"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A playlist of kind `categories`, or an unknown title |
| 404 | `not_found` | No such entry |

## removePlaylistItem

`DELETE /playlists/{playlistId}/items/{itemId}` · permission `playlists:write` (admin, manager) · restricted keys: yes, only playlists of their streams

Removes one entry, named by the `id` of the entry and not of the title.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/playlists/72294686-b785-4e4b-a297-82e9f98d6c33/items/31705026-a45f-4029-8e23-4c9a6e038abd"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## Objects

Fields of the answers on this page.

### Playlist

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `stream_id` | uuid or `null` | Stream the playlist belongs to; `null` if every stream may use it |
| `kind` | `tracks` \| `categories` | `tracks` (a list of titles) or `categories` (every title of some categories) |
| `shuffle` | boolean | Random order instead of the order of the list |
| `category_ids` | array of uuid | Categories |
| `item_count` | integer | Number of entries of a playlist of titles |
| `playable_count` | integer or `null` | Ready titles it can play; a title listed twice counts twice |
| `playable_duration_ms` | integer or `null` | `duration_ms` of these titles added up |
| `playable_state` | `current` \| `updating` | Whether the two values above are up to date |
| `is_default` | boolean | Plays on streams without an own base playlist |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

### PlaylistDetail

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `stream_id` | uuid or `null` | Stream the playlist belongs to; `null` if every stream may use it |
| `kind` | `tracks` \| `categories` | `tracks` (a list of titles) or `categories` (every title of some categories) |
| `shuffle` | boolean | Random order instead of the order of the list |
| `category_ids` | array of uuid | Categories |
| `item_count` | integer | Number of entries of a playlist of titles |
| `playable_count` | integer or `null` | Ready titles it can play; a title listed twice counts twice |
| `playable_duration_ms` | integer or `null` | `duration_ms` of these titles added up |
| `playable_state` | `current` \| `updating` | Whether the two values above are up to date |
| `is_default` | boolean | Plays on streams without an own base playlist |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |
| `items` | array of `PlaylistEntry` object | Entries in order; each has its own `id` and the title as `media` |

---

[Back to the API overview](README.md)
