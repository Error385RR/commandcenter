# Change log

## Unified `ccctl` command

- Extracted coordinator, agent, and owner CLI startup into reusable internal packages.
- Made `ccctl` dispatch to `coordinator`, `agent`, and owner CLI modes. Calling `ccctl` with no mode or with an owner command keeps the ordinary CLI convenient; `ccctl cli` is also available explicitly.
- Kept the existing `cmd/coordinator`, `cmd/agent`, and `cmd/cc` entry points as compatibility wrappers around the shared startup code.
- Updated systemd service units and agent pairing to invoke the installed `/usr/local/bin/ccctl` executable. The installer now copies one executable, and uninstall preserves it while another CommandCenter service unit remains installed.
- Added a shared service-manager interface with systemd and runit implementations, automatic detection, and `CCCTL_SERVICE_MANAGER` override.
- Added `start`, `stop`, `restart`, `status`, and `logs` management commands. Runit services run in the foreground, recreate the coordinator runtime directory on startup, and send output to `svlogd`.
- Added signal-driven shutdown for the coordinator listeners so runit can stop the foreground process cleanly.
- Added an isolated runit lifecycle test that checks generated service files, manager actions, and persistent-data preservation. It skips on Windows because creating service symlinks requires Linux privileges.
- Added the Phase 3 gateway core: one-time local admin bootstrap, salted credential verifiers, memory-only expiring sessions, explicit viewer/operator/administrator permissions, sensitive-action confirmation gates, audit records, and shared Owner API use cases over the existing Unix socket.
- Added `ccctl gateway` foreground startup and local `bootstrap-admin`/`check` commands. At the time of Phase 3, the gateway opened no network listener; the Web adapter was planned for a later phase.
- Added gateway application tests for credential storage, session isolation, CSRF validation, permission enforcement, confirmation gates, and mutation auditing.
- Synchronized setup, gateway security, and plugin documentation.
- Phase 4: added the embedded Web interface and JSON API over the shared gateway application. The service listens on loopback by default, uses Secure/HttpOnly/SameSite Strict cookies, enforces exact Origin and CSRF checks, and applies login/API rate limits. Added gateway web security and session tests.
- `ccctl gateway` now serves the Web adapter with configurable `-listen` and `-origin` flags and graceful shutdown. Documented local use and TLS reverse proxy requirements.
- Fixed Windows test cleanup by closing agent file roots on shutdown, and made the Unix socket permission assertion conditional on platforms with POSIX socket mode semantics.
- Expanded the TUI setup flow with agent pairing fields and gateway state/socket/listen/origin fields. The TUI still launches the existing `ccctl` commands, preserving the scriptable CLI path.
- Kept one-shot CLI output in a TUI result screen until dismissed; interactive actions such as logs continue to use the terminal directly.
- Reworked the TUI into an overview and agent browser with per-agent details, capabilities and grant controls, individual command submission, persistent result polling, and command history.
- Added a local agent service configuration form for coordinator URL, shared folder, and plugin folder. Remote agent host settings remain host-local because the Owner API has no remote configuration operation.
- Added saved gateway settings, gateway service install/reconfigure and lifecycle controls, and gateway installation through the shared service manager. The gateway service account receives access to the coordinator Owner API socket group.
- Batch dispatch remains deferred.
- Added bracketed-paste handling to TUI setup and command fields so long join tokens can be pasted while remaining masked.
- Added a Windows Service Control Manager backend for the agent with automatic startup, graceful stop handling, status and lifecycle controls, and Application event logging. Windows installation keeps the executable under Program Files and protects service state under ProgramData; coordinator and gateway services remain Linux-only.
- Made the interrupted-command recovery test deterministic on Windows by avoiding a zero-resolution heartbeat-age comparison.

Verification performed on Windows with Go 1.26.4:

- `go test ./cmd/ccctl ./cmd/cc ./cmd/agent ./cmd/coordinator` passed.
- The unified executable built successfully. `ccctl --help`, `ccctl coordinator -h`, and `ccctl agent -h` displayed the expected mode and flag help.
- Earlier Windows runs exposed an open-file cleanup failure in `internal/agent/TestSearchStaysInsideRoot`; cleanup now closes file roots. The Owner API transport test is skipped on Windows because it uses Unix-domain sockets.
- `go test ./internal/gateway ./internal/gatewayapp ./cmd/ccctl` passed. The gateway file permission tests skip on Windows.
- `go vet ./...` and a Linux amd64 `ccctl` cross-build passed.
- WSL could not be used for a Linux run: `wsl.exe --list --quiet` returned `Wsl/E_ACCESSDENIED`.
- Latest verification: `go test ./...`, `go vet ./...`, and a Linux amd64 `ccctl` cross-build passed on Windows.
- Added approval-only agent enrollment: agents with a trusted coordinator CA fingerprint can submit a pending request without a one-time join string; the coordinator owner approves it from the TUI pending-enrollment screen or the existing CLI. Requests have per-address throttling, a pending-request cap, and no command access before approval.
- Documented approval-only enrollment for interactive agents and Linux/Windows service installation, including the coordinator CA fingerprint trust requirement.
- Hardened approval-only enrollment: an owner must open a five-minute in-memory request window; pending requests expire after ten minutes, can be rejected, require valid signed CSRs, and revoked IDs require a fresh one-time pairing token.
- Made the TUI and Web approval prompts require the first 12 characters of the key fingerprint displayed on the agent. Added API and coordinator enrollment coverage.
- Kept gateway listeners on loopback unless `-allow-remote` is explicit; preserved the coordinator supplementary group in systemd and runit gateway services.
- Ignored the local gateway state and Owner API socket, fixed the gateway credential test directory mode and runit lifecycle fixture, and corrected setup and enrollment decision documentation.
