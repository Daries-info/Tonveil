# Change log

Every change made through the API is recorded with the key that made it. Secrets are masked.

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [listAudit](#listaudit) | `GET /audit` | `audit:read` | Change log, newest first |

## listAudit

`GET /audit` · permission `audit:read` (admin) · restricted keys: no

Changes, the newest first. For older ones pass `before` with the `id` of the last entry.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `before` | integer (1–) |  | Only entries with a smaller `id`; use the last one of the page before |
| `limit` | integer (1–500, default 100) |  | Entries per page |

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/audit?limit=3"
```

Answer `200` (lists shortened):

```json
{
  "items": [
    {
      "action": "key.revoke",
      "actor_key_id": "5f7954e2-8f45-4172-8948-f113c3662cf6",
      "actor_name": "owner",
      "at": "2026-12-26T10:09:56.726322Z",
      "changes": {
        "before": {
          "all_streams": false,
          "expires_at": null,
          "id": "4724fdba-d23c-4cee-be7f-e88a5e89ad85",
          "name": "studio desk",
          "prefix": "tv_Ab12Cd34",
          "revoked_at": "2026-12-26T10:09:56.726322Z",
          "role": "operator",
          "stream_ids": ["f30ec67b-9ac4-493e-af59-a88d2f3b4e51"]
        }
      },
      "id": 63,
      "resource_id": "4724fdba-d23c-4cee-be7f-e88a5e89ad85",
      "resource_type": "key"
    },
    {
      "action": "stream.stop",
      "actor_key_id": "5f7954e2-8f45-4172-8948-f113c3662cf6",
      "actor_name": "owner",
      "at": "2026-12-26T10:09:56.714309Z",
      "changes": {},
      "id": 62,
      "resource_id": "f30ec67b-9ac4-493e-af59-a88d2f3b4e51",
      "resource_type": "stream"
    }
  ]
}
```

## Objects

Fields of the answers on this page.

### AuditEntry

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | integer | Identifier |
| `at` | time | When |
| `actor_key_id` | uuid or `null` | Key that did it; `null` for the key from `.env` |
| `actor_name` | string | Name of that key |
| `action` | string | For example `stream.update` or `media.upload` |
| `resource_type` | string | Kind of thing that was changed |
| `resource_id` | string | Its identifier |
| `changes` | object | What changed; secrets are masked |

---

[Back to the API overview](README.md)
