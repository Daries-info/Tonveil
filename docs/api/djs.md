# DJs

DJ accounts are separate from API keys: a DJ uses them only to send audio, not to use this API. An account works on the streams it is allowed on. See [the DJ guide](../dj.md).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listDjs](#listdjs) | `GET /djs` | `djs:read` | All DJ accounts |
| [createDj](#createdj) | `POST /djs` | `djs:write` | Create a DJ account |
| [getDj](#getdj) | `GET /djs/{djId}` | `djs:read` | One DJ account |
| [updateDj](#updatedj) | `PATCH /djs/{djId}` | `djs:write` | Change a DJ account |
| [deleteDj](#deletedj) | `DELETE /djs/{djId}` | `djs:write` | Delete a DJ account |
| [listStreamDjs](#liststreamdjs) | `GET /streams/{streamId}/djs` | `djs:read` | DJs allowed on this stream |
| [grantStreamDj](#grantstreamdj) | `PUT /streams/{streamId}/djs/{djId}` | `djs:write` | Allow a DJ on the stream |
| [revokeStreamDj](#revokestreamdj) | `DELETE /streams/{streamId}/djs/{djId}` | `djs:write` | Withdraw access |

## listDjs

`GET /djs` · permission `djs:read` (admin, manager, operator) · restricted keys: no

All DJ accounts, sorted by name. Passwords are never returned.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/djs"
```

Answer `200`:

```json
{
  "items": [
    {
      "created_at": "2026-12-26T10:08:22.600094Z",
      "display_name": "Anna",
      "enabled": true,
      "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
      "stream_ids": [],
      "updated_at": "2026-12-26T10:08:22.600094Z",
      "username": "anna"
    },
    {
      "created_at": "2026-12-26T10:08:22.637289Z",
      "display_name": "",
      "enabled": true,
      "id": "908908b2-efb4-45ae-9a84-01e4a9bb91b4",
      "stream_ids": [],
      "updated_at": "2026-12-26T10:08:22.637289Z",
      "username": "spare"
    }
  ]
}
```

## createDj

`POST /djs` · permission `djs:write` (admin, manager) · restricted keys: no

Creates an account. It can send only after it is allowed on a stream with `grantStreamDj`. Send the body from a file so that the password does not show up in the process list.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `username` | string | yes | Login name of the DJ, unique regardless of case |
| `display_name` | string (max 100 chars) |  | Name shown to listeners and in the history |
| `password` | string (max 200 chars) | yes | Password, 10 to 200 characters. Stored as a hash, never returned |
| `enabled` | boolean (default true) |  | Whether it is in use |

**Example**

`dj.json`:

```json
{
  "username": "anna",
  "display_name": "Anna",
  "password": "<password>"
}
```

```sh
curl --cacert server.pem -H @auth.txt -X POST -H 'Content-Type: application/json' \
  -d @dj.json \
  "$API/djs"
```

Answer `201`:

```json
{
  "created_at": "2026-12-26T10:08:22.600094Z",
  "display_name": "Anna",
  "enabled": true,
  "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
  "stream_ids": [],
  "updated_at": "2026-12-26T10:08:22.600094Z",
  "username": "anna"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 409 | `conflict` | The username is taken |

## getDj

`GET /djs/{djId}` · permission `djs:read` (admin, manager, operator) · restricted keys: no

One account.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/djs/fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83"
```

Answer `200`:

```json
{
  "created_at": "2026-12-26T10:08:22.600094Z",
  "display_name": "Anna",
  "enabled": true,
  "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
  "stream_ids": [],
  "updated_at": "2026-12-26T10:08:22.600094Z",
  "username": "anna"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## updateDj

`PATCH /djs/{djId}` · permission `djs:write` (admin, manager) · restricted keys: no

Changes only the fields that are sent. `enabled: false` disconnects the DJ and blocks further logins.

**Body** (JSON)

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `username` | string |  | Login name of the DJ, unique regardless of case |
| `display_name` | string (max 100 chars) |  | Name shown to listeners and in the history |
| `password` | string (max 200 chars) |  | Password, 10 to 200 characters. Stored as a hash, never returned |
| `enabled` | boolean |  | Whether it is in use |

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PATCH -H 'Content-Type: application/json' \
  -d '{"display_name": "Anna K."}' \
  "$API/djs/fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83"
```

Answer `200`:

```json
{
  "created_at": "2026-12-26T10:08:22.600094Z",
  "display_name": "Anna K.",
  "enabled": true,
  "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
  "stream_ids": [],
  "updated_at": "2026-12-26T10:08:22.650763Z",
  "username": "anna"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 400 | `validation_failed` | A field is missing, unknown or out of range |
| 404 | `not_found` | No such entry |
| 409 | `conflict` | The username is taken |

## deleteDj

`DELETE /djs/{djId}` · permission `djs:write` (admin, manager) · restricted keys: no

Deletes the account and disconnects it. The history keeps the name.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/djs/908908b2-efb4-45ae-9a84-01e4a9bb91b4"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such entry |

## listStreamDjs

`GET /streams/{streamId}/djs` · permission `djs:read` (admin, manager, operator) · restricted keys: only their own streams

Accounts that may send to this stream.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/djs"
```

Answer `200`:

```json
{
  "items": [
    {
      "created_at": "2026-12-26T10:08:22.600094Z",
      "display_name": "Anna K.",
      "enabled": true,
      "id": "fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83",
      "stream_ids": ["f30ec67b-9ac4-493e-af59-a88d2f3b4e51"],
      "updated_at": "2026-12-26T10:08:22.650763Z",
      "username": "anna"
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |

## grantStreamDj

`PUT /streams/{streamId}/djs/{djId}` · permission `djs:write` (admin, manager) · restricted keys: only their own streams

Allows an account to send to a stream. Doing it twice changes nothing.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X PUT "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/djs/fd6b8e0b-9fbb-4c1a-b601-2b971e1b1e83"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream or DJ |

## revokeStreamDj

`DELETE /streams/{streamId}/djs/{djId}` · permission `djs:write` (admin, manager) · restricted keys: only their own streams

Withdraws the access and disconnects the DJ from this stream.

**Example**

```sh
curl --cacert server.pem -H @auth.txt -X DELETE "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/djs/908908b2-efb4-45ae-9a84-01e4a9bb91b4"
```

Answer: `204` without a body.

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | The DJ has no access to this stream |

## Objects

Fields of the answers on this page.

### Dj

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | Identifier |
| `username` | string | Login name of the DJ, unique regardless of case |
| `display_name` | string | Name shown to listeners and in the history |
| `enabled` | boolean | Whether it is in use |
| `stream_ids` | array of uuid | Restricted keys only see their own streams here |
| `created_at` | time | When it was created |
| `updated_at` | time | When it was last changed |

---

[Back to the API overview](README.md)
