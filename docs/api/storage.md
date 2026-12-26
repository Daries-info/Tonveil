# Storage locations and import folders

Audio files live in storage locations: directories below the media directory that only the server writes to. Import folders are inboxes that are emptied into the library. All operations here need `storage:manage`, which only admins have.

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listLocations](#listlocations) | `GET /storage-locations` | `storage:manage` | Storage locations with free space |
| [createLocation](#createlocation) | `POST /storage-locations` | `storage:manage` | Add a directory below the media directory |
| [updateLocation](#updatelocation) | `PATCH /storage-locations/{locationId}` | `storage:manage` | Change a storage location |
| [deleteLocation](#deletelocation) | `DELETE /storage-locations/{locationId}` | `storage:manage` | Remove a storage location; files stay |
| [checkLocation](#checklocation) | `POST /storage-locations/{locationId}/check` | `storage:manage` | Compare a location with the database |
| [listImportFolders](#listimportfolders) | `GET /import-folders` | `storage:manage` | Import folders and their last run |
| [createImportFolder](#createimportfolder) | `POST /import-folders` | `storage:manage` | Add a directory that is emptied into the library |
| [runImport](#runimport) | `POST /import-folders/run` | `storage:manage` | Import now instead of at the next interval |
| [updateImportFolder](#updateimportfolder) | `PATCH /import-folders/{folderId}` | `storage:manage` | Change an import folder |
| [deleteImportFolder](#deleteimportfolder) | `DELETE /import-folders/{folderId}` | `storage:manage` | Stop importing a directory; files stay |

## listLocations

`GET /storage-locations` · permission `storage:manage` (admin) · restricted keys: no

All storage locations with free space. `available: false` means the directory is not mounted or not reachable; its titles are then skipped.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/storage-locations"
```

Answer `200`:

```json
{
  "items": [
    {
      "available": true,
      "checking": false,
      "free_bytes": 1998680064,
      "id": "742cc1cb-e8e1-4e64-b60b-817575030940",
      "last_check_at": null,
      "media_count": 0,
      "name": "Music",
      "path": "music",
      "reserve_mb": 100,
      "total_bytes": 2006138880
    },
    {
      "available": true,
      "checking": false,
      "free_bytes": 1998680064,
      "id": "36bac026-f902-4835-8509-2616536c56e9",
      "last_check_at": null,
      "media_count": 0,
      "name": "Archive",
      "path": "archive",
      "reserve_mb": 1024,
      "total_bytes": 2006138880
    }
  ]
}
```

## createLocation

`POST /storage-locations` · permission `storage:manage` (admin) · restricted keys: no

Makes a directory below the media directory a storage location. It must exist, be writable for the server and be **empty**; existing files come in through an import folder. `.` stands for the whole media directory; a new installation has an empty folder `music` in it, delete that first.

The server writes a marker file there. It tells a mounted share from an empty directory left behind by a missing mount.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `path` | string (max 500 chars) | yes | Directory below the media directory |
| `reserve_mb` | integer (0–100000000, default 1024) |  | Free space that uploads and imports leave untouched |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Music", "path": "music", "reserve_mb": 100}' \
  "$API/storage-locations"
```

Answer `201`:

```json
{
  "available": true,
  "checking": false,
  "free_bytes": 1998684160,
  "id": "742cc1cb-e8e1-4e64-b60b-817575030940",
  "last_check_at": null,
  "media_count": 0,
  "name": "Music",
  "path": "music",
  "reserve_mb": 100,
  "total_bytes": 2006138880
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 409 | `not_empty` | The directory holds files |
| 409 | `conflict` | It overlaps another location or import folder, or name or path are taken |
| 409 | `location_unavailable` | The directory cannot be read |
| 409 | `read_only` | The server cannot write there |

## updateLocation

`PATCH /storage-locations/{locationId}` · permission `storage:manage` (admin) · restricted keys: no

Changes name, path or reserve. A new path must be an empty directory, like for a new location, or the old directory itself moved there as a whole, including its marker file `.tonveil-location`. Then `checkLocation` finds the titles again.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `path` | string (max 500 chars) |  | New directory, empty or moved there with its marker |
| `reserve_mb` | integer (0–100000000) |  | Free space that uploads and imports leave untouched |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"reserve_mb": 2048}' \
  "$API/storage-locations/36bac026-f902-4835-8509-2616536c56e9"
```

Answer `200`:

```json
{
  "available": true,
  "checking": false,
  "free_bytes": 1998680064,
  "id": "36bac026-f902-4835-8509-2616536c56e9",
  "last_check_at": null,
  "media_count": 0,
  "name": "Archive",
  "path": "archive",
  "reserve_mb": 2048,
  "total_bytes": 2006138880
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | Overlap, or name or path taken |
| 503 | `busy` | A check or import uses the location |

## deleteLocation

`DELETE /storage-locations/{locationId}` · permission `storage:manage` (admin) · restricted keys: no

Forgets a location. The files stay on disk. If titles are stored there, it refuses unless `remove_media=true`, which deletes their entries from the library.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `remove_media` | boolean |  | Also remove the entries of the titles stored there |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/storage-locations/36bac026-f902-4835-8509-2616536c56e9"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `not_empty` | Titles are stored there |
| 503 | `busy` | A check or import uses the location |

## checkLocation

`POST /storage-locations/{locationId}/check` · permission `storage:manage` (admin) · restricted keys: no

Compares the directory with the database in the background: titles whose file is gone become `missing`, files that came back are taken again, files moved by hand from another location are followed. The result is in `listLocations` (`last_check`) and in the `library.check` event.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/storage-locations/742cc1cb-e8e1-4e64-b60b-817575030940/check"
```

Answer: `202` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `location_unavailable` | The directory is not reachable |
| 503 | `busy` | A check or import runs already |

## listImportFolders

`GET /import-folders` · permission `storage:manage` (admin) · restricted keys: no

All import folders with the counts of their last run.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/import-folders"
```

Answer `200`:

```json
{
  "items": [
    {
      "available": true,
      "category_ids": ["c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
      "id": "677943b2-fd62-4c9d-9065-56afadf2ed17",
      "importing": false,
      "last_result": {
        "duplicates": 0,
        "errors": 0,
        "failed": 0,
        "imported": 1,
        "restored": 0,
        "waiting": 0
      },
      "last_run_at": "2026-12-26T10:08:47.262411Z",
      "name": "Uploads of the team",
      "path": "incoming",
      "type": "music"
    }
  ]
}
```

## createImportFolder

`POST /import-folders` · permission `storage:manage` (admin) · restricted keys: no

Adds an inbox below the media directory. Audio files put there are moved into the library every `import_interval_minutes`, once they have not changed for `import_settle_seconds`.

Files the library already has are moved to `duplicates/` inside the folder, broken or too large ones to `failed/`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `path` | string (max 500 chars) | yes | Directory below the media directory |
| `type` | `music` \| `jingle` \| `ad` \| `other` |  | Type of title: `music`, `jingle`, `ad` or `other` |
| `category_ids` | array of uuid |  | Categories |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "Incoming", "path": "incoming", "type": "music", "category_ids": ["c47849ce-86aa-4b06-b5e0-0bd315d84cfb"]}' \
  "$API/import-folders"
```

Answer `201`:

```json
{
  "available": true,
  "category_ids": ["c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
  "id": "677943b2-fd62-4c9d-9065-56afadf2ed17",
  "importing": false,
  "last_run_at": null,
  "name": "Incoming",
  "path": "incoming",
  "type": "music"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 409 | `conflict` | It overlaps a location or another import folder, or name or path are taken |
| 409 | `location_unavailable` | The directory cannot be read |
| 409 | `read_only` | The server cannot write there |

## runImport

`POST /import-folders/run` · permission `storage:manage` (admin) · restricted keys: no

Starts an import now. The answer comes at once; follow it with the `library.import` event or `listImportFolders`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/import-folders/run"
```

Answer: `202` without a body.

## updateImportFolder

`PATCH /import-folders/{folderId}` · permission `storage:manage` (admin) · restricted keys: no

Changes name, path, type or categories.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) |  | Name |
| `path` | string (max 500 chars) |  | Directory below the media directory |
| `type` | `music` \| `jingle` \| `ad` \| `other` |  | Type of title: `music`, `jingle`, `ad` or `other` |
| `category_ids` | array of uuid |  | Categories |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"name": "Uploads of the team"}' \
  "$API/import-folders/677943b2-fd62-4c9d-9065-56afadf2ed17"
```

Answer `200`:

```json
{
  "available": true,
  "category_ids": ["c47849ce-86aa-4b06-b5e0-0bd315d84cfb"],
  "id": "677943b2-fd62-4c9d-9065-56afadf2ed17",
  "importing": false,
  "last_run_at": null,
  "name": "Uploads of the team",
  "path": "incoming",
  "type": "music"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | Overlap, or name or path taken |
| 503 | `busy` | An import runs |

## deleteImportFolder

`DELETE /import-folders/{folderId}` · permission `storage:manage` (admin) · restricted keys: no

Stops importing from a directory. Files in it stay.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/import-folders/677943b2-fd62-4c9d-9065-56afadf2ed17"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 503 | `busy` | An import runs |

## Objects

Fields of the answers on this page.

### Location

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `path` | string | Directory below the media directory |
| `reserve_mb` | integer | Free space that uploads and imports leave untouched |
| `available` | boolean | Mounted and reachable |
| `free_bytes` | integer | Free space of the file system |
| `total_bytes` | integer | Size of the file system |
| `media_count` | integer | Titles stored here, without removed ones |
| `checking` | boolean | A check is running |
| `last_check_at` | time or `null` | When the last check finished |
| `last_check` | object | Counts of the last or the running check |

### ImportFolder

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `path` | string | Directory below the media directory |
| `type` | `music` \| `jingle` \| `ad` \| `other` | Type of title: `music`, `jingle`, `ad` or `other` |
| `category_ids` | array of uuid | Categories |
| `available` | boolean | Mounted and reachable |
| `importing` | boolean | An import is running |
| `last_run_at` | time or `null` | When the last import finished |
| `last_result` | object | Counts of the last run |

---

[Back to the API overview](README.md)
