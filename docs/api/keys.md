# API keys

Every program that uses the API has its own key with a role. Keys can be limited to single streams and can expire. See [roles](README.md#roles-and-permissions).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listKeys](#listkeys) | `GET /keys` | `keys:manage` | All API keys (without secrets) |
| [createKey](#createkey) | `POST /keys` | `keys:manage` | Create a key; the secret only appears in this response |
| [getKey](#getkey) | `GET /keys/{keyId}` | `keys:manage` | One key |
| [revokeKey](#revokekey) | `DELETE /keys/{keyId}` | `keys:manage` | Revoke a key (applies immediately, open WebSockets are closed) |

## listKeys

`GET /keys` · permission `keys:manage` (admin) · restricted keys: no

All keys, including revoked ones. Secrets are not stored and cannot be listed.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/keys"
```

Answer `200`:

```json
{
  "items": [
    {
      "all_streams": true,
      "created_at": "2026-12-26T10:08:07.805239Z",
      "expires_at": null,
      "id": "5f7954e2-8f45-4172-8948-f113c3662cf6",
      "last_used_at": "2026-12-26T10:08:07.810964Z",
      "name": "owner",
      "prefix": "tv_Ab12Cd34",
      "revoked_at": null,
      "role": "admin",
      "stream_ids": []
    },
    {
      "all_streams": false,
      "created_at": "2026-12-26T10:08:22.685545Z",
      "expires_at": null,
      "id": "4724fdba-d23c-4cee-be7f-e88a5e89ad85",
      "last_used_at": null,
      "name": "studio desk",
      "prefix": "tv_Ab12Cd34",
      "revoked_at": null,
      "role": "operator",
      "stream_ids": ["f30ec67b-9ac4-493e-af59-a88d2f3b4e51"]
    }
  ]
}
```

## createKey

`POST /keys` · permission `keys:manage` (admin) · restricted keys: no

Creates a key. **The `secret` is only in this answer**, store it now.

The key from `.env` (`ADMIN_API_KEY`) stops working the moment the first key with role `admin` is created.

Without `stream_ids` the key sees all streams. With `stream_ids` it is restricted to these; admin keys cannot be restricted.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `name` | string (max 100 chars) | yes | Name |
| `role` | `admin` \| `manager` \| `operator` \| `viewer` | yes | `admin`, `manager`, `operator` or `viewer` |
| `all_streams` | boolean |  | Whether the key sees every stream |
| `stream_ids` | array of uuid |  | Streams it belongs to |
| `expires_at` | time or `null` |  | When the key stops working; `null` for never |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -H 'Content-Type: application/json' \
  -d '{"name": "owner", "role": "admin"}' \
  "$API/keys"
```

Answer `201`:

```json
{
  "all_streams": true,
  "created_at": "2026-12-26T10:08:07.805239Z",
  "expires_at": null,
  "id": "5f7954e2-8f45-4172-8948-f113c3662cf6",
  "last_used_at": null,
  "name": "owner",
  "prefix": "tv_Ab12Cd34",
  "revoked_at": null,
  "role": "admin",
  "secret": "tv_…",
  "stream_ids": []
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 400 | `validation_failed` | `all_streams: true` together with `stream_ids`, a restricted admin key, or `expires_at` in the past |

## getKey

`GET /keys/{keyId}` · permission `keys:manage` (admin) · restricted keys: no

One key by its ID.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/keys/4724fdba-d23c-4cee-be7f-e88a5e89ad85"
```

Answer `200`:

```json
{
  "all_streams": false,
  "created_at": "2026-12-26T10:08:22.685545Z",
  "expires_at": null,
  "id": "4724fdba-d23c-4cee-be7f-e88a5e89ad85",
  "last_used_at": null,
  "name": "studio desk",
  "prefix": "tv_Ab12Cd34",
  "revoked_at": null,
  "role": "operator",
  "stream_ids": ["f30ec67b-9ac4-493e-af59-a88d2f3b4e51"]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## revokeKey

`DELETE /keys/{keyId}` · permission `keys:manage` (admin) · restricted keys: no

Makes a key invalid at once and closes its event connections. The entry stays in the list with `revoked_at`.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/keys/4724fdba-d23c-4cee-be7f-e88a5e89ad85"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |
| 409 | `last_admin_key` | It is the last active admin key, or the last one without expiry date |

## Objects

Fields of the answers on this page.

### ApiKey

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `name` | string | Name |
| `role` | `admin` \| `manager` \| `operator` \| `viewer` | `admin`, `manager`, `operator` or `viewer` |
| `prefix` | string | First characters to recognise the key |
| `all_streams` | boolean | Whether the key sees every stream |
| `stream_ids` | array of uuid | Streams it belongs to |
| `expires_at` | time or `null` | When the key stops working; `null` for never |
| `revoked_at` | time or `null` | When the key was revoked; `null` if it was not |
| `last_used_at` | time or `null` | Last request made with it |
| `created_at` | time | When it was created |

---

[Back to the API overview](README.md)
