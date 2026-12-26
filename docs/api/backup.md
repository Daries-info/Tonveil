# Backup

Settings and runs of the backup. The guide with targets, encryption and restoring is [docs/backup.md](../backup.md). Only admins have `backup:manage`.

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getBackup](#getbackup) | `GET /backup` | `backup:manage` | Backup settings and the last run |
| [setBackup](#setbackup) | `PUT /backup` | `backup:manage` | Change the backup settings |
| [testBackupTarget](#testbackuptarget) | `POST /backup/target/test` | `backup:manage` | Check that a backup target can be written |
| [runBackup](#runbackup) | `POST /backup/run` | `backup:manage` | Start a backup now |
| [listBackupSnapshots](#listbackupsnapshots) | `GET /backup/snapshots` | `backup:manage` | Complete snapshots on the target, the newest first |

## getBackup

`GET /backup` · permission `backup:manage` (admin) · restricted keys: no

Settings, the last run with its result and the next planned one. Passwords, keys and the passphrase are never returned; `login` only says which kind of SFTP login is stored.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/backup"
```

Answer `200`:

```json
{
  "configured": true,
  "contents": {
    "audit_log": true,
    "location_ids": [],
    "media_types": ["music", "jingle", "ad", "other"],
    "play_log": true,
    "statistics": true
  },
  "emergency_key": null,
  "encrypted": true,
  "keep": 7,
  "key_id": "67aa98c4c283d54a",
  "last_error": null,
  "last_finished_at": "2026-12-26T10:08:51.11459Z",
  "last_snapshot": "20261226T100850Z",
  "last_started_at": "2026-12-26T10:08:50.673327Z",
  "last_status": "ok",
  "login": null,
  "next_run_at": "2026-12-27T02:30:00Z",
  "running": false,
  "schedule": {
    "frequency": "daily",
    "time": "03:30",
    "timezone": "Europe/Berlin",
    "weekday": 1
  },
  "target": {
    "path": "",
    "type": "folder"
  },
  "warnings": []
}
```

## setBackup

`PUT /backup` · permission `backup:manage` (admin) · restricted keys: no

Changes the settings. Fields that are left out keep their value; `target` is replaced as a whole.

**The first time encryption is on**, a `passphrase` is required and the answer holds the `emergency_key`. It is shown this one time. Keep it: it opens the backup when the passphrase is lost.

A new `passphrase` needs `old_passphrase` or `emergency_key`. `new_key: true` starts a new key pair instead; old snapshots then stay readable with the old passphrase only.

A new target must be reachable and writable. A target of another installation is refused unless `adopt` is `true`. An SFTP target needs the confirmed `host_key` and `password` or `private_key`, see [backup.md](../backup.md#sftp-targets).

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `target` | `BackupTarget` object |  | New target; replaces the stored one as a whole |
| `contents` | `BackupContents` object |  | What is saved |
| `schedule` | `BackupSchedule` object |  | When the backup runs by itself |
| `keep` | integer (1–365) |  | Number of snapshots that stay on the target |
| `encrypted` | boolean |  | Turn encryption on or off |
| `passphrase` | string (max 200 chars) |  | Passphrase to set, at least 10 characters |
| `old_passphrase` | string (max 200 chars) |  | Current passphrase, when changing it |
| `emergency_key` | string (max 200 chars) |  | Emergency key, instead of the current passphrase |
| `new_key` | boolean |  | Make a new key pair |
| `adopt` | boolean |  | Take over a target of another installation |

**Example**

`backup.json`:

```json
{
  "passphrase": "<your passphrase>",
  "schedule": {
    "frequency": "daily",
    "time": "03:30",
    "timezone": "Europe/Berlin"
  },
  "keep": 7
}
```

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d @backup.json \
  "$API/backup"
```

Answer `200`:

```json
{
  "configured": true,
  "contents": {
    "audit_log": true,
    "location_ids": [],
    "media_types": ["music", "jingle", "ad", "other"],
    "play_log": true,
    "statistics": true
  },
  "emergency_key": "AGE-SECRET-KEY-1…",
  "encrypted": true,
  "keep": 7,
  "key_id": "67aa98c4c283d54a",
  "last_error": null,
  "last_finished_at": null,
  "last_snapshot": null,
  "last_started_at": null,
  "last_status": null,
  "login": null,
  "next_run_at": "2026-12-27T02:30:00Z",
  "running": false,
  "schedule": {
    "frequency": "daily",
    "time": "03:30",
    "timezone": "Europe/Berlin",
    "weekday": 1
  },
  "target": {
    "path": "",
    "type": "folder"
  },
  "warnings": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | Missing or wrong passphrase, or a path that is not allowed |
| 409 | `conflict` | Target of another installation, unconfirmed or changed host key, missing login, target overlaps the media, or a run is going on |
| 409 | `location_unavailable` | The target cannot be written |

## testBackupTarget

`POST /backup/target/test` · permission `backup:manage` (admin) · restricted keys: no

Checks that a target can be used; without a body the configured one. For a new SFTP server without `host_key` it does not log in: it returns the fingerprint of the server so that you can compare it first. `owner` says whose backup is there.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `target` | `BackupTarget` object |  | Target to try; the configured one if left out |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{}' \
  "$API/backup/target/test"
```

Answer `200`:

```json
{
  "host_key": null,
  "host_key_type": null,
  "owner": "this"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 409 | `conflict` | Changed host key or missing login |
| 409 | `location_unavailable` | The target cannot be reached or written; the message says why |

## runBackup

`POST /backup/run` · permission `backup:manage` (admin) · restricted keys: no

Starts a backup now and answers at once. Follow it with `getBackup` (`running`, `last_status`) or the events `backup.finished` and `backup.failed`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/backup/run"
```

Answer: `202` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 409 | `conflict` | No backup is configured, or one is running |

## listBackupSnapshots

`GET /backup/snapshots` · permission `backup:manage` (admin) · restricted keys: no

The complete snapshots on the target, the newest first. `damaged` means its list of files cannot be read; then nothing is removed from the target until that is solved.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/backup/snapshots"
```

Answer `200`:

```json
{
  "items": [
    {
      "created_at": "2026-12-26T10:08:50Z",
      "damaged": false,
      "encrypted": true,
      "files": 6,
      "key_id": "67aa98c4c283d54a",
      "name": "20261226T100850Z"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 409 | `conflict` | No backup is configured, or the target belongs to another installation |
| 409 | `location_unavailable` | The target cannot be reached, or is not mounted |

## Objects

Fields of the answers on this page.

### Backup

| Field | Type | Meaning |
| --- | --- | --- |
| `configured` | boolean | Backup settings have been saved once |
| `login` | `password` \| `key` or `null` | Kind of login stored for an SFTP target |
| `running` | boolean | A run is going on |
| `target` | `BackupTarget` object | Where to, see `BackupTarget` |
| `contents` | `BackupContents` object | What is saved, see `BackupContents` |
| `schedule` | `BackupSchedule` object | When, see `BackupSchedule` |
| `keep` | integer | Number of snapshots that stay on the target |
| `encrypted` | boolean | Whether snapshots are encrypted |
| `key_id` | string or `null` | Name of the key pair in use |
| `emergency_key` | string or `null` | Only in the answer that made the key pair |
| `next_run_at` | time or `null` | Next scheduled run |
| `last_started_at` | time or `null` | Start of the last run |
| `last_finished_at` | time or `null` | End of the last run |
| `last_status` | string or `null` | ok, warnings or failed |
| `last_error` | string or `null` | Why the last run failed |
| `last_snapshot` | string or `null` | Name of the last complete snapshot |
| `warnings` | array of string | What the last run could not copy |

### BackupTarget

| Field | Type | Meaning |
| --- | --- | --- |
| `type` | `folder` \| `sftp` | Type of title: `music`, `jingle`, `ad` or `other` |
| `path` | string (max 500 chars) | `folder`: directory below the backup directory; empty is the directory itself. `sftp`: absolute, or relative to the directory the login starts in; empty is that directory. |
| `host` | string (max 253 chars) | Name or IP address of the SFTP server |
| `port` | integer (1–65535) | SSH port, 22 if left out |
| `user` | string (max 100 chars) | Account on the SFTP server |
| `host_key` | string (max 100 chars) | Confirmed fingerprint of the SFTP server, `SHA256:...`. It may be left out for the server already in use; `POST /backup/target/test` shows it for a new one. |
| `password` | string (max 200 chars) | Password of the account |
| `private_key` | string (max 20000 chars) | Private key of the account without a passphrase, instead of a password |

### BackupContents

| Field | Type | Meaning |
| --- | --- | --- |
| `media_types` | array of `music` \| `jingle` \| `ad` \| `other` | Types of titles whose audio files are copied; empty copies none |
| `location_ids` | array of uuid | Restricts the audio files to these storage locations; empty means all |
| `statistics` | boolean | Listener statistics |
| `play_log` | boolean | What was played |
| `audit_log` | boolean | Who changed what |

### BackupSchedule

| Field | Type | Meaning |
| --- | --- | --- |
| `frequency` | `off` \| `daily` \| `weekly` | `off`, `daily` or `weekly` |
| `time` | string | Time of day as HH:MM |
| `weekday` | integer (1–7) | Day of a weekly backup, 1 = Monday |
| `timezone` | string (max 64 chars) | IANA name such as Europe/Berlin |

### BackupTestResult

| Field | Type | Meaning |
| --- | --- | --- |
| `owner` | `none` \| `this` \| `other` \| `unconfirmed` | Which installation the target belongs to; `unconfirmed` means the host key has to be confirmed first |
| `host_key` | string or `null` | Fingerprint the SFTP server presents, if not confirmed yet |
| `host_key_type` | string or `null` | Algorithm of that key, e.g. ssh-ed25519 |

### BackupSnapshot

| Field | Type | Meaning |
| --- | --- | --- |
| `name` | string | Name of the snapshot: its time in UTC |
| `created_at` | time | When it was created |
| `encrypted` | boolean | Whether it needs the passphrase |
| `key_id` | string or `null` | Key pair that opens it |
| `files` | integer | Number of audio files |
| `damaged` | boolean | Its list of files cannot be read |

---

[Back to the API overview](README.md)
