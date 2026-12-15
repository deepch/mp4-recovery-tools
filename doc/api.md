# HTTP API

The service is `mp4recover-svc`. It listens on `MP4RECOVER_ADDR` (default `:8080`) and serves this API and the page from the same origin. Repairs keep running after the client that created the job disconnects.

A job status is `queued`, `running`, `succeeded`, or `failed`.

Errors use this JSON shape. The code is the contract. The message is a short explanation.

```json
{"error":{"code":"not_mp4","message":"not an mp4"}}
```

These four codes are the ones a caller hits first:

| Code | HTTP | When |
| --- | --- | --- |
| `not_mp4` | 415 | The upload is not an MP4. No job is created. |
| `too_large` | 413 | The upload is over `MP4RECOVER_MAX_BYTES` (default 2147483648). The message is `file is too large`. No job is created. |
| `local_path_disabled` | 400 | JSON `local_path` was sent while `MP4RECOVER_ALLOW_LOCAL_PATH` is off. |
| `encrypted` | 200 on the job | The job status is `failed`. The tracks that remain are encrypted, so no output file is published. `error.code` is `encrypted`. |

`GET /v1/meta` reports the limit as `max_bytes`.

## POST /v1/jobs

Creates a job. Two bodies share this route.

A browser sends `multipart/form-data` with one file field named `file`.

A desktop window sends `Content-Type: application/json`:

```json
{"local_path":"/Users/me/Videos/input.mp4"}
```

`local_path` is accepted only when `allow_local_path` is true. The public service leaves that false. The desktop process turns it on for its own loopback listener.

Accepted:

```http
HTTP/1.1 202 Accepted
Content-Type: application/json

{"id":"job_0123456789abcdef0123456789abcdef","status":"queued"}
```

The id is `job_` plus 32 hex characters.

| Result | HTTP | `error.code` |
| --- | --- | --- |
| Job created | 202 | |
| No file and no path | 400 | `bad_request` |
| `local_path` while the flag is off | 400 | `local_path_disabled` |
| Path is not a regular file | 400 | `local_path_invalid` |
| Body ended early | 400 | `upload_incomplete` |
| Over the limit | 413 | `too_large` |
| Not an MP4 | 415 | `not_mp4` |

## GET /v1/jobs/{id}

Returns the job. An unknown id is 404 and `not_found`.

While the repair runs, `status` is `queued` and then `running`. `report` is null until success.

```json
{
  "id": "job_0123456789abcdef0123456789abcdef",
  "status": "running",
  "filename": "input.mp4",
  "report": null,
  "error": null,
  "warnings": []
}
```

Success:

```json
{
  "id": "job_0123456789abcdef0123456789abcdef",
  "status": "succeeded",
  "filename": "input.mp4",
  "report": {
    "input_bytes": 40000000,
    "output_bytes": 12400000,
    "bytes_kept": 12000000,
    "duration_estimate_ms": 72000,
    "duration_estimated": true,
    "truncated": true,
    "tracks": [
      {
        "id": 1,
        "kind": "video",
        "codec": "avc1",
        "samples_kept": 1800,
        "samples_dropped": 40,
        "timescale": 90000,
        "duration_ms": 72000
      }
    ],
    "warnings": [{"code": "truncated_mdat"}]
  },
  "error": null,
  "warnings": [{"code": "truncated_mdat"}]
}
```

`filename` is the upload name, not the download name.

When the job has succeeded, `boxes` lists the input container in tree order. Each item has `type`, `offset`, `size`, and `depth`. A top-level box has `depth` 0. The field is omitted while the job is queued, running, or failed. The repair does not read this list.

```json
"boxes": [
  {"type": "ftyp", "offset": 0, "size": 32, "depth": 0},
  {"type": "moov", "offset": 32, "size": 1769, "depth": 0}
]
```

Failure leaves `report` null, sets `error`, and keeps any warnings gathered before the refusal:

```json
{
  "id": "job_0123456789abcdef0123456789abcdef",
  "status": "failed",
  "filename": "input.mp4",
  "report": null,
  "error": {"code": "encrypted", "message": "no playable track remains"},
  "warnings": [{"code": "encrypted"}]
}
```

Other failure codes from the engine are `nothing_kept`, `file_too_large` (a sample offset does not fit in the 32-bit sample table), `inconsistent_output`, and `canceled`. A job that was `queued` or `running` when the process stopped comes back as `failed` with `interrupted`.

## GET /v1/jobs/{id}/output

Returns the repaired file when `status` is `succeeded`.

- 200, `Content-Type: video/mp4`, and `Content-Disposition: attachment` with a name that ends in `.recovered.mp4`.
- 409 and `not_ready` when the job exists and is not `succeeded`.
- 404 and `not_found` when the id is unknown.

The download name keeps letters, digits, `.`, `_`, and `-` from the upload stem, and replaces every other character with `_`. An empty stem becomes `recovered.mp4`.

## POST /v1/jobs/{id}/save

Copies a succeeded job to a local path. The desktop window uses this after the system save dialog. The body is JSON:

```json
{"local_path":"/Users/me/Movies/input.recovered.mp4"}
```

| Result | HTTP | `error.code` |
| --- | --- | --- |
| Copied | 204 | |
| `local_path` is off | 400 | `local_path_disabled` |
| Missing path, or the parent directory does not exist | 400 | `bad_request` or `local_path_invalid` |
| Job is not `succeeded` | 409 | `not_ready` |
| The destination already exists | 409 | `exists` |
| Unknown id | 404 | `not_found` |

The destination is created with `O_EXCL`. An existing file is not replaced.

## GET /v1/meta

```json
{"shell":"server","allow_local_path":false,"max_bytes":2147483648}
```

On the desktop process, `shell` is `desktop` and `allow_local_path` is `true`. The page uses `shell` to choose **Browse**: a file input on the service, the system dialog in the window.

`GET /healthz` returns 200 and the text `ok`. `DELETE /v1/jobs/{id}` returns 204 and removes the job directory. A second delete of the same id is 404.
