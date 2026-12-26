# Listener statistics

Sums about listeners per stream. No address of a listener is stored; how listeners are counted is described in [operations](../operations.md#listener-statistics).

| Operation | Request | Permission | Purpose |
| --- | --- | --- | --- |
| [getStatistics](#getstatistics) | `GET /streams/{streamId}/statistics` | `streams:read` | Listener numbers of a stream |

## getStatistics

`GET /streams/{streamId}/statistics` · permission `streams:read` (admin, manager, operator, viewer) · restricted keys: only their own streams

Sums per hour, day or month in the time zone of the stream.

- `seconds` is the listening time of all listeners together, `bytes` the audio sent to them.
- `sessions` counts connections of at least 10 seconds.
- `peak_listeners` is there without `group_by`.
- `unique_listeners` and `returning_listeners` are there per day and month without `group_by`, because they cannot be added up.
- With `group_by`, every entry names its `country`, `format` or `bitrate`.

Sums are written once a minute; different listeners are counted every five minutes per day and once an hour per month.

**Query parameters**

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `from` | time |  | Start; 24 hours, 30 days or 12 months before `to`, by interval |
| `to` | time |  | End; now if left out |
| `interval` | `hour` \| `day` \| `month` |  | Size of one entry |
| `group_by` | `country` \| `format` \| `bitrate` |  | Split the sums |

**Example**

```sh
curl --cacert server.pem -H @auth.txt "$API/streams/f30ec67b-9ac4-493e-af59-a88d2f3b4e51/statistics"
```

Answer `200`:

```json
{
  "items": [
    {
      "bytes": 364324,
      "peak_listeners": 1,
      "returning_listeners": 0,
      "seconds": 15,
      "sessions": 1,
      "start": "2026-12-26T00:00:00+01:00",
      "unique_listeners": 1
    }
  ]
}
```

**Errors**

| Status | `code` | When |
| --- | --- | --- |
| 404 | `not_found` | No such stream, or a restricted key without access to it |
| 400 | `validation_failed` | `from` is not before `to`, or more than 5000 entries: narrow the period |

## Objects

Fields of the answers on this page.

### StatisticsEntry

| Field | Type | Meaning |
| --- | --- | --- |
| `start` | time | Start of the hour, day or month |
| `sessions` | integer | Sessions of at least 10 seconds that began in it |
| `seconds` | integer | Listening time of all listeners |
| `bytes` | integer | Audio sent |
| `peak_listeners` | integer | Most listeners at the same time |
| `unique_listeners` | integer | Different listeners |
| `returning_listeners` | integer | Listeners who had been there on an earlier day |
| `country` | string | Two letter country code; empty if unknown |
| `format` | string | Only with `group_by=format` |
| `bitrate` | integer | Only with `group_by=bitrate` |

---

[Back to the API overview](README.md)
