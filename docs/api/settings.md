# Settings, certificate and country database

Settings that hold for the whole server, the TLS certificate and the optional GeoLite2 account. Every setting is explained in [configuration](../configuration.md#settings).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getSettings](#getsettings) | `GET /settings` | `settings:read` | Global settings |
| [updateSettings](#updatesettings) | `PATCH /settings` | `settings:write` | Change settings (applies immediately) |
| [getTls](#gettls) | `GET /tls` | `tls:manage` | The active certificate (without the private key) |
| [setTls](#settls) | `PUT /tls` | `tls:manage` | Install a certificate (used for new connections, no restart) |
| [getGeoip](#getgeoip) | `GET /geoip` | `settings:read` | State of the country database |
| [setGeoip](#setgeoip) | `PUT /geoip` | `settings:write` | Set the MaxMind account for GeoLite2 |
| [deleteGeoip](#deletegeoip) | `DELETE /geoip` | `settings:write` | Remove the account and the country database |
| [updateGeoip](#updategeoip) | `POST /geoip/update` | `settings:write` | Look for a new country database now |

## getSettings

`GET /settings` · permission `settings:read` (admin, manager) · restricted keys: no

All global settings with their current values.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/settings"
```

Answer `200`:

```json
{
  "artist_distance_minutes": 120,
  "auth_failure_limit": 10,
  "auth_failure_window_seconds": 300,
  "history_retention_days": 400,
  "import_batch_size": 100,
  "import_interval_minutes": 5,
  "import_settle_seconds": 60,
  "listener_retention_days": 90,
  "loudness_normalization": true,
  "loudness_target_lufs": -14,
  "max_encoders": 20,
  "max_listeners": 10000,
  "max_listeners_per_ip": 50,
  "max_upload_mb": 1024,
  "port_range_max": 8999,
  "port_range_min": 8000,
  "rotation_high_hours": 3,
  "rotation_low_hours": 24,
  "rotation_medium_hours": 6,
  "skip_silence": true,
  "weight_high": 3,
  "weight_low": 1,
  "weight_medium": 2
}
```

## updateSettings

`PATCH /settings` · permission `settings:write` (admin) · restricted keys: no

Changes only the settings that are sent; they apply at once.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `port_range_min` | integer (1024–65535) |  | Lowest port given to streams |
| `port_range_max` | integer (1024–65535) |  | Highest port given to streams |
| `auth_failure_limit` | integer (1–1000) |  | Failed logins of one address before it is blocked |
| `auth_failure_window_seconds` | integer (10–86400) |  | Period over which failed logins are counted |
| `max_encoders` | integer (1–1000) |  | Encoders running at the same time, over all streams |
| `max_listeners` | integer (1–1000000) |  | Listeners of the whole server |
| `max_listeners_per_ip` | integer (1–1000000) |  | Connections of one address |
| `rotation_low_hours` | integer (0–720) |  | Hours before a music title of level `low` plays again |
| `rotation_medium_hours` | integer (0–720) |  | The same for `medium` |
| `rotation_high_hours` | integer (0–720) |  | The same for `high` |
| `weight_low` | integer (1–100) |  | How often a title of level `low` is drawn, relative to the others |
| `weight_medium` | integer (1–100) |  | The same for `medium` |
| `weight_high` | integer (1–100) |  | The same for `high` |
| `artist_distance_minutes` | integer (0–10080) |  | Minutes before the same artist plays again |
| `loudness_normalization` | boolean |  | Play all titles equally loud |
| `loudness_target_lufs` | integer (-30–-5) |  | Loudness aimed at |
| `skip_silence` | boolean |  | Skip silence at the start and end of titles |
| `max_upload_mb` | integer (1–102400) |  | Largest file that is taken, MB |
| `history_retention_days` | integer (1–36500) |  | How long the history is kept |
| `import_interval_minutes` | integer (0–1440) |  | Minutes between two imports, 0 only on request |
| `import_batch_size` | integer (1–10000) |  | Most files one import takes |
| `listener_retention_days` | integer (32–400) |  | How long single listener sessions are kept |
| `import_settle_seconds` | integer (1–3600) |  | How long a file must stay unchanged before it is imported |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"port_range_min": 8200, "port_range_max": 8299, "import_settle_seconds": 1}' \
  "$API/settings"
```

Answer `200`:

```json
{
  "artist_distance_minutes": 120,
  "auth_failure_limit": 10,
  "auth_failure_window_seconds": 300,
  "history_retention_days": 400,
  "import_batch_size": 100,
  "import_interval_minutes": 5,
  "import_settle_seconds": 1,
  "listener_retention_days": 90,
  "loudness_normalization": true,
  "loudness_target_lufs": -14,
  "max_encoders": 20,
  "max_listeners": 10000,
  "max_listeners_per_ip": 50,
  "max_upload_mb": 1024,
  "port_range_max": 8299,
  "port_range_min": 8200,
  "rotation_high_hours": 3,
  "rotation_low_hours": 24,
  "rotation_medium_hours": 6,
  "skip_silence": true,
  "weight_high": 3,
  "weight_low": 1,
  "weight_medium": 2
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | `port_range_min` is not below `port_range_max` |

## getTls

`GET /tls` · permission `tls:manage` (admin) · restricted keys: no

The certificate the server presents, without the private key.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/tls"
```

Answer `200`:

```json
{
  "dns_names": ["localhost", "radio.example"],
  "fingerprint_sha256": "5e092e2f01db445af3601fd944340e363653f06e78d8dcefb50b052367449f30",
  "not_after": "2031-12-26T10:08:07Z",
  "not_before": "2026-12-26T09:08:07Z",
  "self_signed": true,
  "subject": "CN=Tonveil (self-signed)"
}
```

## setTls

`PUT /tls` · permission `tls:manage` (admin) · restricted keys: no

Installs a certificate, for example one from Let's Encrypt. It is used for new connections at once, on the API port and on all stream ports, and stored in the database.

Renewal is not automatic: send the new certificate again. The CLI can do this with `tonveil tls set`.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `certificate_pem` | string (max 65536 chars) | yes | Certificate including intermediate certificates |
| `private_key_pem` | string (max 16384 chars) | yes | Private key of the certificate, PEM. Never returned |

**Example**

`tls.json`:

```json
{
  "certificate_pem": "-----BEGIN CERTIFICATE-----\n…",
  "private_key_pem": "-----BEGIN PRIVATE KEY-----\n…"
}
```

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d @tls.json \
  "$API/tls"
```

Answer `200`:

```json
{
  "dns_names": ["radio.example"],
  "fingerprint_sha256": "51a9a1e5e75d1cbbd84f1c04ffb8f2a0ae86dbab0f8632087956bfaedcde79f2",
  "not_after": "2027-01-25T10:09:56Z",
  "not_before": "2026-12-26T10:09:56Z",
  "self_signed": false,
  "subject": "CN=radio.example"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | Certificate and key do not belong together, are expired or not PEM; `details.reason` says what |

## getGeoip

`GET /geoip` · permission `settings:read` (admin, manager) · restricted keys: no

Whether a MaxMind account is stored and how old the country database is.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/geoip"
```

Answer `200`:

```json
{
  "attribution": "This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com",
  "configured": false
}
```

## setGeoip

`PUT /geoip` · permission `settings:write` (admin) · restricted keys: no

Stores a MaxMind account for the free GeoLite2 country database and downloads it. **Optional**: without an account Tonveil never contacts MaxMind and the statistics have no countries. The database is then checked once a day.

If you show country numbers, the license of the data requires the `attribution` text next to them.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `account_id` | string | yes | Account ID of your MaxMind account |
| `license_key` | string (max 200 chars) | yes | License key of that account; stored, never returned |

**Example**

`geoip.json`:

```json
{"account_id": "123456", "license_key": "<license key>"}
```

```sh
curl --cacert server.pem -H @auth.txt -X PUT -H 'Content-Type: application/json' \
  -d @geoip.json \
  "$API/geoip"
```

Answer `200` with the state as in `getGeoip`.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |

## deleteGeoip

`DELETE /geoip` · permission `settings:write` (admin) · restricted keys: no

Removes the account and the downloaded database. Countries already counted stay in the statistics.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/geoip"
```

Answer `404`:

```json
{
  "error": {
    "code": "not_found",
    "message": "Not found"
  }
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No account is stored |

## updateGeoip

`POST /geoip/update` · permission `settings:write` (admin) · restricted keys: no

Looks for a new database now instead of at the next daily check.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X POST "$API/geoip/update"
```

Answer: `202` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 409 | `conflict` | No account is stored |
| 429 | `rate_limited` | Asked less than a minute ago |

## Objects

Fields of the answers on this page.

### Settings

| Field | Type | Meaning |
| --- | --- | --- |
| `port_range_min` | integer | Lowest port given to streams |
| `port_range_max` | integer | Highest port given to streams |
| `auth_failure_limit` | integer | Failed logins of one address before it is blocked |
| `auth_failure_window_seconds` | integer | Period over which failed logins are counted |
| `max_encoders` | integer | Encoders running at the same time, over all streams |
| `max_listeners` | integer | Listeners of the whole server |
| `max_listeners_per_ip` | integer | Connections of one address |
| `rotation_low_hours` | integer | Hours before a music title of level `low` plays again |
| `rotation_medium_hours` | integer | The same for `medium` |
| `rotation_high_hours` | integer | The same for `high` |
| `weight_low` | integer | How often a title of level `low` is drawn, relative to the others |
| `weight_medium` | integer | The same for `medium` |
| `weight_high` | integer | The same for `high` |
| `artist_distance_minutes` | integer | Minutes before the same artist plays again |
| `loudness_normalization` | boolean | Play all titles equally loud |
| `loudness_target_lufs` | integer | Loudness aimed at |
| `skip_silence` | boolean | Skip silence at the start and end of titles |
| `max_upload_mb` | integer | Largest file that is taken, MB |
| `history_retention_days` | integer | How long the history is kept |
| `import_interval_minutes` | integer | Minutes between two imports, 0 only on request |
| `import_batch_size` | integer | Most files one import takes |
| `import_settle_seconds` | integer | How long a file must stay unchanged before it is imported |
| `listener_retention_days` | integer | How long single listener sessions are kept |

### TlsInfo

| Field | Type | Meaning |
| --- | --- | --- |
| `self_signed` | boolean | The certificate was made by Tonveil itself |
| `subject` | string | Subject of the certificate |
| `dns_names` | array of string | Host names it is valid for |
| `not_before` | time | Start of validity |
| `not_after` | time | End of validity |
| `fingerprint_sha256` | string | SHA-256 of the certificate; clients use it to recognise the server |

### Geoip

| Field | Type | Meaning |
| --- | --- | --- |
| `configured` | boolean | A MaxMind account is stored |
| `account_id` | string | MaxMind account ID |
| `database_built_at` | time | Age of the country database; absent without one |
| `downloaded_at` | time | When it was downloaded |
| `checked_at` | time | Last look for a new one |
| `last_error` | string | Why the last download failed |
| `attribution` | string | Notice that the license of the data requires |

---

[Back to the API overview](README.md)
