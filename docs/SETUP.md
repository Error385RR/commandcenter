# Setup and run

## You need
- Go 1.26.4 or newer
- Git
- Internet access on the first run, to download Go modules

## 1. Check the build
```
go test ./...
```
Run this from the branch you intend to build.

## 2. One machine
Run everything from the project folder.

Build the unified command once:
```
go build -o ccctl ./cmd/ccctl
```

**Terminal 1, the coordinator (leave running):**
```
./ccctl coordinator
```

**Terminal 2, get a join string (valid once, for 10 minutes):**
```
./ccctl admin token
```
Copy the `Join` value. This is the fallback when the agent does not already have a trusted coordinator CA fingerprint.

**Terminal 3, the agent (leave running):**
```
./ccctl agent -join JOIN -id laptop -root PATH_TO_A_FOLDER
```
It prints an approval command and waits. `-root` is optional and enables file search.

For approval-only enrollment, pass the coordinator URL and its 64-character SHA-256 CA fingerprint instead of a join string:
```
./ccctl agent -auto-enroll -id laptop -url https://COORDINATOR_HOST:27465 -ca CA_FINGERPRINT -root PATH_TO_A_FOLDER
```
The coordinator prints the CA fingerprint at startup. Before starting the agent, the owner opens a five-minute request window with `./ccctl admin allow-requests 5m` or in the TUI by pressing `p`, then `w`. The agent submits a pending request and waits for approval. Compare its key fingerprint with the value shown by the agent: the TUI asks you to type the first 12 matching characters; the CLI command is `./ccctl admin approve laptop KEY`. Pending requests expire after 10 minutes. Use `./ccctl admin reject laptop` to remove a request; rejected or revoked IDs require a new pairing token. The CA fingerprint must come from a trusted source.

**Back in terminal 2:**
```
./ccctl admin approve laptop KEY
./ccctl admin capabilities laptop
./ccctl admin grant laptop system.status
./ccctl system status --device laptop
```
The last command should report `"Status": "SUCCEEDED"`.

Later, start the agent with `./ccctl agent` (add `-root` again if you want search).

## 3. Two machines or a VM
1. Use the same steps, with the agent on the other machine and a new `-id`.
2. For a VM, set its network adapter to Bridged.
3. On the coordinator machine, allow port 27465 for both TCP and UDP.
4. If the agent cannot find the coordinator, add `-url https://COORDINATOR_IP:27465`. This is also needed over a VPN such as Tailscale.

## Install as Linux services
`ccctl` detects systemd or runit on Linux. Void Linux uses runit; make sure `sv` is available and `/var/service` exists. Set `CCCTL_SERVICE_MANAGER=systemd` or `CCCTL_SERVICE_MANAGER=runit` to select explicitly. Windows selects its native Service Control Manager backend automatically; `CCCTL_SERVICE_MANAGER=windows` can select it explicitly.

```
go build -o ccctl ./cmd/ccctl
sudo ./ccctl install coordinator
sudo ./ccctl admin token
```
On the agent machine, build the same way, then either use the join-string flow:
```
sudo ./ccctl install agent -join JOIN -id laptop -root /srv/shared
```
or use approval-only enrollment with the trusted CA fingerprint:
```
sudo ./ccctl install agent -auto-enroll -id laptop -url https://COORDINATOR_IP:27465 -ca CA_FINGERPRINT -root /srv/shared
```
Before the agent makes the request, the coordinator owner runs `sudo ccctl admin allow-requests 5m` or opens the TUI pending-enrollments screen and presses `w`. The installer waits while the owner compares the agent key fingerprint and approves it in the TUI, or runs `sudo ccctl admin approve laptop KEY`, then installs the service. Pending requests expire after 10 minutes. The URL can be omitted when LAN discovery works.

- The installed command is `ccctl`; use `ccctl coordinator`, `ccctl agent`, or `ccctl` followed by an owner command.
- The agent runs as the user `ccagent`, so that user needs read access to the `-root` folder. Home folders often block it.
- Use `ccctl start|stop|status|restart|logs|uninstall coordinator|agent` for either manager. Logs use the system journal on systemd and `svlogd` files on runit.

## Install the agent as a Windows service
Build `ccctl.exe` and use an elevated PowerShell window for installation and lifecycle commands. Windows service management currently supports the agent role; the coordinator and gateway still require Linux because their Owner API uses a Unix socket.

```powershell
go build -o ccctl.exe ./cmd/ccctl
.\ccctl.exe install agent -join JOIN -id desktop -url https://COORDINATOR_HOST:27465 -root D:\Shared
# Or, when you have the trusted coordinator CA fingerprint:
.\ccctl.exe install agent -auto-enroll -id desktop -url https://COORDINATOR_HOST:27465 -ca CA_FINGERPRINT -root D:\Shared
& "$env:ProgramFiles\CommandCenter\ccctl.exe" status agent
```

The installer copies `ccctl.exe` into `%ProgramFiles%\CommandCenter`, pairs the agent into `%ProgramData%\CommandCenter\commandcenter-agent`, registers it with Windows Service Control Manager to start automatically, and starts it. After the coordinator approves the agent, it reconnects automatically. Manage it with `& "$env:ProgramFiles\CommandCenter\ccctl.exe" <action> agent`, where `<action>` is `start`, `stop`, `status`, `restart`, `logs`, or `uninstall`. Logs prints recent Windows Application event entries. The service runs as the built-in LocalService account; grant `NT AUTHORITY\LOCAL SERVICE` read access to any shared or plugin folders it needs. Uninstall removes the service but keeps its state and pairing keys.

For automatic enrollment, open a five-minute request window on the coordinator first with `ccctl admin allow-requests 5m` (or press `w` on the TUI pending-enrollments screen). The request remains blocked from access until the owner compares the key fingerprint shown on the Windows agent with the TUI or Web approval prompt.
- Uninstalling removes service definitions and keeps keys and persistent data.
- Anyone in the `commandcenter` group has full owner control. Add users with care.

## Gateway and terminal dashboard
See [Gateway Web service](GATEWAY.md) for gateway setup, permissions, and security. The Web interface is served at `http://localhost:8787` by default after the administrator is bootstrapped.

Run `ccctl tui` on the coordinator host to open the keyboard-driven dashboard. The Owner API currently uses a Unix-domain socket, so run the TUI on Linux, macOS, or WSL rather than native Windows. The overview shows agent availability and recent activity. Press `a` to browse agents; select one to inspect status, capabilities and grants, run an individual command, or review its command history. Capability changes ask for confirmation. The selected agent is added to commands automatically. Press `g` for gateway setup and lifecycle controls, or `s` for coordinator and local agent service controls. One-shot output remains visible until you press Enter or Esc; log following runs interactively in the terminal.

The agent service menu can pair an agent using a join string or approval-only enrollment with a trusted coordinator CA fingerprint. The owner must open the request window first. The coordinator TUI lists pending enrollment requests under `p`; press `w` to allow requests for five minutes, `x` to reject a request, or Enter to compare the pending key with the value shown on the agent. The gateway menu saves state directory, Owner API socket, listen address, and allowed browser origin in the per-user `commandcenter/gateway.json` settings file. The gateway service uses the saved settings; its state path must be under `/var/lib`. The gateway service keeps the coordinator group as a supplementary group when it uses `/run/commandcenter/owner.sock`.

Bootstrap the first administrator on the coordinator host:
```
sudo ccctl gateway bootstrap-admin -state /var/lib/commandcenter-gateway
```
It prints a random credential once and stores only a salted verifier in `auth.json`, under a directory with mode `0700` and a file with mode `0600`. Keep the credential in a password manager. There is no default password. The gateway auth file currently requires Unix file permissions.

Check local Owner API connectivity with `sudo ccctl gateway check -state /var/lib/commandcenter-gateway`. Run `sudo ccctl gateway -state /var/lib/commandcenter-gateway` to start the foreground application process; it stops on SIGINT or SIGTERM. Application sessions are memory-only and expire after 12 hours. Remote adapters will use the gateway permission checks and audit records rather than the Owner API socket directly.

## Backup and restore
`sudo ccctl admin backup` prints a new folder under `/var/lib/commandcenter/backups/`. Copy it somewhere safe; it contains the CA private key. Backups are not removed automatically.

To restore:
```
sudo ccctl stop coordinator
sudo cp -r BACKUP/commandcenter.db BACKUP/coordinator-ca /var/lib/commandcenter/
sudo chown -R commandcenter:commandcenter /var/lib/commandcenter
sudo ccctl start coordinator
```
An old backup also restores old trust: revoke again any device revoked since it was taken.

## Commands
| Command | Grant needed |
|---|---|
| `device list` | none |
| `device status --device ID` | none |
| `system status --device ID` | `system.status` |
| `process list --device ID` (Linux agents only) | `process.list` |
| `files search --device ID --path . --name TEXT` | `files.search` |

Prefix each with `ccctl` (or `go run ./cmd/ccctl` during development).

| Owner command | Purpose |
|---|---|
| `admin token` | New join string |
| `admin allow-requests 5m` | Open an approval-only enrollment window |
| `admin peers` | Paired and pending devices |
| `admin approve ID KEY` | Approve a pending device |
| `admin reject ID` | Reject a pending request; the ID needs a token to enroll again |
| `admin capabilities ID` | What a device offers and what is granted |
| `admin grant ID NAME` / `admin ungrant ID NAME` | Change permissions |
| `admin revoke ID` | Remove trust in a device |
| `admin backup` | Save the database and CA |
| `admin history` | Last 20 commands |
| `admin cancel COMMAND_ID` | Cancel a queued command |

## Options
| Program | Flag | Default |
|---|---|---|
| coordinator | `-port` | 27465 |
| coordinator | `-socket` (owner API) | `owner.sock` |
| coordinator | `-offline` (`reject` or `queue`) | `reject` |
| coordinator | `-keep` (finished commands) | `720h` |
| coordinator | `-db` | `commandcenter.db` |
| coordinator | `-ca-dir` | `coordinator-ca` |
| agent | `-port`, `-url` | from the join string, discovery |
| agent | `-state` | `agent-state` |
| ccctl owner CLI | `-socket` (goes before the command) | the service socket if installed, else `owner.sock` |

## Files it creates
Run by hand, `coordinator-ca/`, `commandcenter.db` and `agent-state/` hold keys and state; services use `/var/lib/`. They are ignored by Git; keep them private.

To start over, stop both programs and delete all three. This removes every pairing.

## Problems
| Message | Fix |
|---|---|
| `invalid or expired pairing token` | Run `admin token` again |
| `not paired yet` | Start the agent with `-join` |
| `no coordinator found` | Check it is running and the firewall, or pass `-url` |
| `device is not trusted` | The device was revoked or not approved; pair it again |
| `device is already approved` | Run `admin revoke ID`, then pair again |
| `permission not granted` | Run `admin grant` |
| `device offline` | Start the agent |
| `permission denied` on `owner.sock` | Use `sudo`, or join the `commandcenter` group |
