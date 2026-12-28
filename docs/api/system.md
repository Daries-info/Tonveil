# System

Health check, the API description and the key in use.

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getHealth](#gethealth) | `GET /health` | public | Sign of life without authentication |
| [getOpenapi](#getopenapi) | `GET /openapi.yaml` | public | This API description in the system language |
| [getMe](#getme) | `GET /me` | `authenticated` | The key in use with role and permissions |

## getHealth

`GET /health` · permission public

Answers `ok` when the server and its database work. Needs no key; meant for monitoring and container health checks.

**Example**

```sh
curl --cacert server.pem "$API/health"
```

Answer `200`:

```json
{
  "status": "ok"
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 503 | `unavailable` | The database does not answer |

## getOpenapi

`GET /openapi.yaml` · permission public

The OpenAPI 3 description of this server, in the language set with `TONVEIL_LANG`. Load it into Swagger UI, Postman or a code generator. Needs no key.

**Example**

```sh
curl --cacert server.pem "$API/openapi.yaml"
```

Answer `200` (beginning):

```yaml
openapi: 3.0.3
info:
  title: Tonveil API
  version: "1.0.0"
  description: |
    Administration of the streaming server. HTTPS only.

    **Authentication:** `Authorization: Bearer <API key>`.
…
```

## getMe

`GET /me` · permission `authenticated` · restricted keys: yes

Which key is being used, with its role, permissions and streams, and the version of the server. Good as a first call to check a key.

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/me"
```

Answer `200` (lists shortened):

```json
{
  "all_streams": true,
  "id": "5f7954e2-8f45-4172-8948-f113c3662cf6",
  "name": "owner",
  "permissions": ["streams:read", "streams:write", "streams:control", "djs:read", "djs:write", "keys:manage"],
  "role": "admin",
  "server_version": "0.10.0",
  "stream_ids": []
}
```

## Objects

Fields of the answers on this page.

### Identity

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | uuid | ID of the key; absent for the key from `.env` |
| `name` | string | Name |
| `role` | `admin` \| `manager` \| `operator` \| `viewer` | `admin`, `manager`, `operator` or `viewer` |
| `permissions` | array of string | What the role may do |
| `all_streams` | boolean | Whether the key sees every stream |
| `stream_ids` | array of uuid | Streams of a restricted key |
| `server_version` | string | Version of the server, such as `0.10.0`; `dev` if it was built without one. Servers up to 0.9.1 do not send it |

---

[Back to the API overview](README.md)
