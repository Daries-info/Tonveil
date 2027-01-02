# Tonveil API

Everything Tonveil can do is available through this HTTPS API: 86 operations. The [command line tool](../cli.md) uses the same API.

- [Basics](#basics): address, keys, certificate
- [Roles and permissions](#roles-and-permissions)
- [Requests and answers](#requests-and-answers)
- [Errors](#errors)
- [All operations](#all-operations)

The machine readable description is [`api/openapi.yaml`](../../api/openapi.yaml) (German: [`openapi.de.yaml`](../../api/openapi.de.yaml)); a running server also serves it at `GET /api/v1/openapi.yaml`.

## Basics

### Address

```
https://<server>:9443/api/v1
```

The port is `API_PORT`, 9443 unless changed. There is no plain HTTP.

### API keys

Every request except `GET /health` and `GET /openapi.yaml` needs a key:

```
Authorization: Bearer tv_…
```

The first key is `ADMIN_API_KEY` from `.env`. It works only while there is no admin key in the database, so [create one](keys.md#createkey) right away, see [getting started](../getting-started.md).

A key on a command line can be read by other users of the computer in the process list. The examples in this reference therefore read it from a file:

```sh
printf 'Authorization: Bearer %s\n' "$KEY" > auth.txt   # or write the line with an editor
chmod 600 auth.txt
```

### Certificate

Without a certificate of your own, Tonveil makes a self-signed one. Clients have to be told to trust it. Fetch it once:

```sh
openssl s_client -connect localhost:9443 </dev/null 2>/dev/null | openssl x509 > server.pem
openssl x509 -in server.pem -noout -fingerprint -sha256
```

**Compare the fingerprint** with the one in the server log (`docker compose logs app | grep fingerprint_sha256`) before using the file, especially over the internet. The self-signed certificate is valid for `localhost`, `127.0.0.1`, `::1` and the machine name of the server; to reach it by another name, [install a certificate](settings.md#settls) for that name. With a certificate from a public authority, leave out `--cacert server.pem`.

### The examples

All examples assume:

```sh
API=https://localhost:9443/api/v1
```

together with the files `auth.txt` and `server.pem` from above. The IDs in them come from a test installation; use the ones of yours.

## Roles and permissions

| Permission | admin | manager | operator | viewer | Allows |
| --- | :-: | :-: | :-: | :-: | --- |
| `streams:read` | ✓ | ✓ | ✓ | ✓ | See streams, status, schedules, history, statistics |
| `streams:write` | ✓ | ✓ | | | Create and change streams, schedules, inserts |
| `streams:control` | ✓ | ✓ | ✓ | | Start, stop, skip, disconnect DJs |
| `djs:read` | ✓ | ✓ | ✓ | | See DJ accounts |
| `djs:write` | ✓ | ✓ | | | Manage DJ accounts and their streams |
| `media:read` | ✓ | ✓ | ✓ | ✓ | Search titles and categories |
| `media:write` | ✓ | ✓ | | | Upload, change and delete titles |
| `playlists:read` | ✓ | ✓ | ✓ | ✓ | See playlists |
| `playlists:write` | ✓ | ✓ | | | Change playlists |
| `events:read` | ✓ | ✓ | ✓ | ✓ | Receive events |
| `settings:read` | ✓ | ✓ | | | Read settings |
| `settings:write` | ✓ | | | | Change settings |
| `keys:manage` | ✓ | | | | Manage API keys |
| `tls:manage` | ✓ | | | | See and install the certificate |
| `storage:manage` | ✓ | | | | Storage locations and import folders |
| `audit:read` | ✓ | | | | Read the change log |
| `backup:manage` | ✓ | | | | Configure and run backups |

### Restricted keys

A key can be limited to single streams (`stream_ids`). It then:

- works with those streams as far as its role allows; other streams answer `404`, as if they did not exist,
- reads titles, rotation plans and categories of the whole library,
- reads shared playlists and reads and changes those of its streams,
- receives only events of its streams,
- is refused everything else with `403`.

## Requests and answers

- Bodies are JSON with `Content-Type: application/json`, except for the two file uploads ([`uploadMedia`](media.md#uploadmedia), [`replaceMediaFile`](media.md#replacemediafile)).
- JSON bodies are at most 128 KB. Unknown fields are refused, so a typo does not go unnoticed.
- `PATCH` changes only the fields that are sent. Where a field may be `null`, sending `null` removes the value.
- Times are RFC 3339 (`2026-12-26T10:08:07Z`), dates `YYYY-MM-DD`, identifiers UUIDs.
- Lists answer as `{"items": [...]}`. The long ones are read in pages: titles with `limit` and `offset` ([`listMedia`](media.md#listmedia)), the change log with `limit` and `before` ([`listAudit`](audit.md#listaudit)).
- `201` answers a creation, `202` work that goes on in the background, `204` success without a body.

## Errors

Every error has the same form:

```json
{
  "error": {
    "code": "validation_failed",
    "message": "Invalid request",
    "details": {"rule": "properties", "reason": "property \"colour\" is unsupported"}
  }
}
```

`code` is fixed and meant for programs. `message` is for people and follows `TONVEIL_LANG`. `details` is only there for some errors: `field`, `rule` and `reason` of a validation error, `media_id` of a duplicate or unknown title, `port` for `port_in_use`.

A request that does not match the description names the violated keyword of the schema as `rule`, such as `maxLength`. Some checks come after that and have rules of their own:

| `rule` | `field` | Meaning |
| --- | --- | --- |
| `blank` | `name`, or `title` of a title | Only blanks. An empty text is already refused by the schema |
| `port_range` | `dj_port` or `listener_port` | Outside the configured range; `min` and `max` are its limits |
| `ports_equal` | `dj_port` or `listener_port` | Both ports are the same; `field` names the changed one, `listener_port` if both changed |
| `timezone` | `timezone` | Unknown time zone of a stream |
| `unknown` | `category_ids`, `stream_id` or `stream_ids` | A category or stream which does not exist, or not any more |

Other checks after the schema answer without `field` and `rule`; show `message` then.

Every operation can answer:

| Status | `code` | Meaning |
| --- | --- | --- |
| 400 | `validation_failed` | The request does not match the description |
| 401 | `unauthorized` | Key missing, wrong, expired or revoked |
| 403 | `forbidden` | The key lacks the permission |
| 404 | `not_found` | No such path or entry |
| 405 | `method_not_allowed` | The path does not take this method |
| 413 | `too_large` | Body too large |
| 429 | `rate_limited` | Too many failed logins from this address; see the `Retry-After` header |
| 500 | `internal` | Error in the server; the log says more |

After `auth_failure_limit` wrong keys within `auth_failure_window_seconds` an address is blocked for a while. Requests with a valid key from the database still go through, so one broken client does not lock out the others behind the same address.

The other codes are listed with the operations: `conflict`, `duplicate`, `port_in_use`, `port_range_exhausted`, `last_admin_key`, `not_empty`, `read_only`, `location_unavailable`, `no_location`, `no_dj`, `not_waiting`, `not_playing`, `changed` (409), `length_required` (411), `unsupported_format` (415), `unavailable`, `busy` (503), `no_space` (507).

## All operations

### [System](system.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getHealth](system.md#gethealth) | `GET /health` | public | Sign of life without authentication |
| [getOpenapi](system.md#getopenapi) | `GET /openapi.yaml` | public | This API description in the system language |
| [getMe](system.md#getme) | `GET /me` | `authenticated` | The key in use with role and permissions |

### [API keys](keys.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listKeys](keys.md#listkeys) | `GET /keys` | `keys:manage` | All API keys (without secrets) |
| [createKey](keys.md#createkey) | `POST /keys` | `keys:manage` | Create a key; the secret only appears in this response |
| [getKey](keys.md#getkey) | `GET /keys/{keyId}` | `keys:manage` | One key |
| [revokeKey](keys.md#revokekey) | `DELETE /keys/{keyId}` | `keys:manage` | Revoke a key (applies immediately, open WebSockets are closed) |

### [Streams](streams.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listStreams](streams.md#liststreams) | `GET /streams` | `streams:read` | Streams the key may see |
| [createStream](streams.md#createstream) | `POST /streams` | `streams:write` | Create a stream |
| [getStream](streams.md#getstream) | `GET /streams/{streamId}` | `streams:read` | One stream |
| [updateStream](streams.md#updatestream) | `PATCH /streams/{streamId}` | `streams:write` | Change a stream |
| [deleteStream](streams.md#deletestream) | `DELETE /streams/{streamId}` | `streams:write` | Delete a stream and release its ports |
| [startStream](streams.md#startstream) | `POST /streams/{streamId}/start` | `streams:control` | Start a stream and open its ports |
| [stopStream](streams.md#stopstream) | `POST /streams/{streamId}/stop` | `streams:control` | Stop a stream and close its ports |
| [restartStream](streams.md#restartstream) | `POST /streams/{streamId}/restart` | `streams:control` | Restart a stream with its stored configuration |
| [getStreamStatus](streams.md#getstreamstatus) | `GET /streams/{streamId}/status` | `streams:read` | What a stream is doing right now |
| [disconnectDj](streams.md#disconnectdj) | `POST /streams/{streamId}/dj/disconnect` | `streams:control` | Disconnect the DJ or free a reserved place |
| [listDjBlocks](streams.md#listdjblocks) | `GET /streams/{streamId}/dj/blocks` | `djs:read` | DJs who are kept out after a disconnect |
| [liftDjBlock](streams.md#liftdjblock) | `DELETE /streams/{streamId}/dj/blocks/{djId}` | `streams:control` | Let a blocked DJ connect again |

### [DJs](djs.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listDjs](djs.md#listdjs) | `GET /djs` | `djs:read` | All DJ accounts |
| [createDj](djs.md#createdj) | `POST /djs` | `djs:write` | Create a DJ account |
| [getDj](djs.md#getdj) | `GET /djs/{djId}` | `djs:read` | One DJ account |
| [updateDj](djs.md#updatedj) | `PATCH /djs/{djId}` | `djs:write` | Change a DJ account |
| [deleteDj](djs.md#deletedj) | `DELETE /djs/{djId}` | `djs:write` | Delete a DJ account |
| [listStreamDjs](djs.md#liststreamdjs) | `GET /streams/{streamId}/djs` | `djs:read` | DJs allowed on this stream |
| [grantStreamDj](djs.md#grantstreamdj) | `PUT /streams/{streamId}/djs/{djId}` | `djs:write` | Allow a DJ on the stream |
| [revokeStreamDj](djs.md#revokestreamdj) | `DELETE /streams/{streamId}/djs/{djId}` | `djs:write` | Withdraw access |

### [Settings, certificate and country database](settings.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getSettings](settings.md#getsettings) | `GET /settings` | `settings:read` | Global settings |
| [updateSettings](settings.md#updatesettings) | `PATCH /settings` | `settings:write` | Change settings (applies immediately) |
| [getTls](settings.md#gettls) | `GET /tls` | `tls:manage` | The active certificate (without the private key) |
| [setTls](settings.md#settls) | `PUT /tls` | `tls:manage` | Install a certificate (used for new connections, no restart) |
| [getGeoip](settings.md#getgeoip) | `GET /geoip` | `settings:read` | State of the country database |
| [setGeoip](settings.md#setgeoip) | `PUT /geoip` | `settings:write` | Set the MaxMind account for GeoLite2 |
| [deleteGeoip](settings.md#deletegeoip) | `DELETE /geoip` | `settings:write` | Remove the account and the country database |
| [updateGeoip](settings.md#updategeoip) | `POST /geoip/update` | `settings:write` | Look for a new country database now |

### [Storage locations and import folders](storage.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listLocations](storage.md#listlocations) | `GET /storage-locations` | `storage:manage` | Storage locations with free space |
| [createLocation](storage.md#createlocation) | `POST /storage-locations` | `storage:manage` | Add a directory below the media directory |
| [updateLocation](storage.md#updatelocation) | `PATCH /storage-locations/{locationId}` | `storage:manage` | Change a storage location |
| [deleteLocation](storage.md#deletelocation) | `DELETE /storage-locations/{locationId}` | `storage:manage` | Remove a storage location; files stay |
| [checkLocation](storage.md#checklocation) | `POST /storage-locations/{locationId}/check` | `storage:manage` | Compare a location with the database |
| [listImportFolders](storage.md#listimportfolders) | `GET /import-folders` | `storage:manage` | Import folders and their last run |
| [createImportFolder](storage.md#createimportfolder) | `POST /import-folders` | `storage:manage` | Add a directory that is emptied into the library |
| [runImport](storage.md#runimport) | `POST /import-folders/run` | `storage:manage` | Import now instead of at the next interval |
| [updateImportFolder](storage.md#updateimportfolder) | `PATCH /import-folders/{folderId}` | `storage:manage` | Change an import folder |
| [deleteImportFolder](storage.md#deleteimportfolder) | `DELETE /import-folders/{folderId}` | `storage:manage` | Stop importing a directory; files stay |

### [Titles, rotation and categories](media.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listMedia](media.md#listmedia) | `GET /media` | `media:read` | Search titles |
| [uploadMedia](media.md#uploadmedia) | `POST /media` | `media:write` | Upload a title; the body is the file |
| [getMedia](media.md#getmedia) | `GET /media/{mediaId}` | `media:read` | One title |
| [updateMedia](media.md#updatemedia) | `PATCH /media/{mediaId}` | `media:write` | Change the data of a title; the file stays as it is |
| [replaceMediaFile](media.md#replacemediafile) | `PUT /media/{mediaId}/file` | `media:write` | Replace the audio file of a title; the body is the new file |
| [deleteMedia](media.md#deletemedia) | `DELETE /media/{mediaId}` | `media:write` | Remove a title |
| [restoreMedia](media.md#restoremedia) | `POST /media/{mediaId}/restore` | `media:write` | Take back a removed title |
| [getRotation](media.md#getrotation) | `GET /media/{mediaId}/rotation` | `media:read` | Rotation plan of a title |
| [setRotation](media.md#setrotation) | `PUT /media/{mediaId}/rotation` | `media:write` | Replace the plan from a day on |
| [setRotationDay](media.md#setrotationday) | `PUT /media/{mediaId}/rotation/{date}` | `media:write` | Set the level of one day |
| [setRotationBulk](media.md#setrotationbulk) | `POST /media/rotation` | `media:write` | Set the rotation plan of many titles |
| [listCategories](media.md#listcategories) | `GET /categories` | `media:read` | All categories |
| [createCategory](media.md#createcategory) | `POST /categories` | `media:write` | Create a category |
| [updateCategory](media.md#updatecategory) | `PATCH /categories/{categoryId}` | `media:write` | Rename a category |
| [deleteCategory](media.md#deletecategory) | `DELETE /categories/{categoryId}` | `media:write` | Delete a category; titles stay, the default category cannot be deleted |
| [assignCategory](media.md#assigncategory) | `POST /categories/{categoryId}/media` | `media:write` | Add and remove titles of a category |

### [Playlists](playlists.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listPlaylists](playlists.md#listplaylists) | `GET /playlists` | `playlists:read` | Playlists |
| [createPlaylist](playlists.md#createplaylist) | `POST /playlists` | `playlists:write` | Create a playlist |
| [getPlaylist](playlists.md#getplaylist) | `GET /playlists/{playlistId}` | `playlists:read` | One playlist with its entries |
| [updatePlaylist](playlists.md#updateplaylist) | `PATCH /playlists/{playlistId}` | `playlists:write` | Change a playlist |
| [deletePlaylist](playlists.md#deleteplaylist) | `DELETE /playlists/{playlistId}` | `playlists:write` | Delete a playlist; the default playlist cannot be deleted |
| [replacePlaylistItems](playlists.md#replaceplaylistitems) | `PUT /playlists/{playlistId}/items` | `playlists:write` | Replace all entries |
| [addPlaylistItems](playlists.md#addplaylistitems) | `POST /playlists/{playlistId}/items` | `playlists:write` | Insert titles |
| [removePlaylistItem](playlists.md#removeplaylistitem) | `DELETE /playlists/{playlistId}/items/{itemId}` | `playlists:write` | Remove one entry |

### [Program: AutoDJ, schedules, inserts and history](program.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [skipTrack](program.md#skiptrack) | `POST /streams/{streamId}/autodj/skip` | `streams:control` | Fade out the running title and play the next |
| [putDjOnAir](program.md#putdjonair) | `POST /streams/{streamId}/dj/on-air` | `streams:control` | Put the waiting DJ on air now |
| [listSchedules](program.md#listschedules) | `GET /streams/{streamId}/schedules` | `streams:read` | Schedules of a stream |
| [createSchedule](program.md#createschedule) | `POST /streams/{streamId}/schedules` | `streams:write` | Play a playlist at certain times |
| [updateSchedule](program.md#updateschedule) | `PATCH /streams/{streamId}/schedules/{scheduleId}` | `streams:write` | Change a schedule |
| [deleteSchedule](program.md#deleteschedule) | `DELETE /streams/{streamId}/schedules/{scheduleId}` | `streams:write` | Delete a schedule |
| [listInserts](program.md#listinserts) | `GET /streams/{streamId}/inserts` | `streams:read` | Inserts of a stream |
| [createInsert](program.md#createinsert) | `POST /streams/{streamId}/inserts` | `streams:write` | Play titles between others, such as jingles and ads |
| [updateInsert](program.md#updateinsert) | `PATCH /streams/{streamId}/inserts/{insertId}` | `streams:write` | Change an insert |
| [deleteInsert](program.md#deleteinsert) | `DELETE /streams/{streamId}/inserts/{insertId}` | `streams:write` | Delete an insert |
| [getHistory](program.md#gethistory) | `GET /streams/{streamId}/history` | `streams:read` | What was on air, newest first |

### [Listener statistics](statistics.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getStatistics](statistics.md#getstatistics) | `GET /streams/{streamId}/statistics` | `streams:read` | Listener numbers of a stream |

### [Backup](backup.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getBackup](backup.md#getbackup) | `GET /backup` | `backup:manage` | Backup settings and the last run |
| [setBackup](backup.md#setbackup) | `PUT /backup` | `backup:manage` | Change the backup settings |
| [testBackupTarget](backup.md#testbackuptarget) | `POST /backup/target/test` | `backup:manage` | Check that a backup target can be written |
| [runBackup](backup.md#runbackup) | `POST /backup/run` | `backup:manage` | Start a backup now |
| [listBackupSnapshots](backup.md#listbackupsnapshots) | `GET /backup/snapshots` | `backup:manage` | Complete snapshots on the target, the newest first |

### [Change log](audit.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listAudit](audit.md#listaudit) | `GET /audit` | `audit:read` | Change log, newest first |

### [Events](events.md)

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [subscribeEvents](events.md#subscribeevents) | `GET /events` | `events:read` | WebSocket with events |
