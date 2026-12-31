# Owner API (v1)

HTTP over a Unix socket. There is no TCP port; access is whatever the socket's file permissions allow.

```
curl --unix-socket owner.sock -H "Content-Type: application/json" \
  -d '{"Text":"system status --device laptop"}' http://commandcenter/v1/commands
```
For the installed service, use `sudo` and `/run/commandcenter/owner.sock`.

## Agent enrollment

These routes are served over the coordinator's TLS agent port. `POST /v1/enroll/request` is accepted only during an in-memory request window opened by the owner with `ccctl admin allow-requests 5m` (maximum 15 minutes); requests expire after ten minutes. Every CSR is parsed and signature-checked, and the owner must approve its key fingerprint before the device receives a certificate. A rejected or revoked device ID requires a one-time pairing token.

| Method and path | Body | Returns |
|---|---|---|
| `POST /v1/enroll` | `{"Token":"...","DeviceID":"...","CSR":"..."}` | Pending enrollment |
| `POST /v1/enroll/request` | `{"DeviceID":"...","CSR":"..."}` | Pending enrollment, only while the owner request window is open |
| `GET /v1/enroll/{device}` | | Certificate after approval; 410 when the request expired |

## Owner API

| Method and path | Body | Returns |
|---|---|---|
| `POST /v1/commands` | `{"Text": "..."}` | `Command`, or `Devices` for `device` commands |
| `GET /v1/commands/{id}` | | `Command` and, when finished, `Result` |
| `POST /v1/admin/token` | | `Token`, `CAFingerprint`, `Join` |
| `GET /v1/admin/peers` | | Peer list |
| `GET /v1/admin/capabilities?device=ID` | | Capabilities and `Granted` |
| `GET /v1/admin/history` | | Last 20 commands |
| `POST /v1/admin/approve` | `{"DeviceID": "...", "Value": "key prefix"}` | |
| `POST /v1/admin/reject` | `{"DeviceID": "..."}` | |
| `POST /v1/admin/allow-requests` | `{"Value": "5m"}` | Opens a short in-memory token-free request window |
| `POST /v1/admin/revoke` | `{"DeviceID": "..."}` | |
| `POST /v1/admin/grant`, `/ungrant` | `{"DeviceID": "...", "Value": "capability"}` | |
| `POST /v1/admin/backup` | | `Path` of the new backup |
| `POST /v1/admin/cancel` | `{"DeviceID": "command ID"}` | |

Request bodies are JSON with that `Content-Type`, up to 1 MiB. Failures use a 4xx or 5xx status with `{"Error": "..."}`; unknown paths return plain 404. A command can be accepted and still fail: check `Command.Status` and `Command.RejectionReason`.

Submitting is asynchronous: poll the command until it is `SUCCEEDED`, `FAILED`, `REJECTED`, `CANCELLED`, `EXPIRED` or `UNKNOWN`.
