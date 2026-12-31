# Gateway application core

The gateway is a separate foreground process. It loads its local authentication state, checks the coordinator's Owner API Unix socket, then serves the embedded Web interface and JSON API.

## Local bootstrap and storage

Run `ccctl gateway bootstrap-admin -state PATH` on the coordinator host. Bootstrap is allowed only when the gateway has no principals. It prints one randomly generated 256-bit administrator credential once. The file stores a salted verifier, never the credential itself. The state directory is set to mode `0700`, and `auth.json` is set to `0600`. There is no default password or credential.

The gateway auth file currently requires Unix file permissions. Use a path under persistent storage, not `/run`. Sessions live in memory, expire after 12 hours, and are invalidated when the gateway process restarts. Each session has a random CSRF token for an interface adapter to validate.

`ccctl gateway check -state PATH` checks that bootstrap exists and that the local Owner API socket responds. `ccctl gateway -state PATH` starts the foreground process at `127.0.0.1:8787`; open `http://localhost:8787`. The default state directory is `gateway-state` in the current directory. The listener and exact allowed browser origin can be set with `-listen` and `-origin`.

On Linux, install the gateway as a managed service with `sudo ccctl install gateway -state /var/lib/commandcenter-gateway`. The installer creates the `ccgateway` service account, bootstraps an administrator if the selected state directory has no `auth.json`, and prints the one-time credential. When using the installed coordinator socket, the gateway account is added to the `commandcenter` group so it can access `/run/commandcenter/owner.sock`. Manage it with `ccctl status|start|stop|restart|logs|uninstall gateway`; uninstall keeps gateway state. The TUI saves gateway options to the current user's config and can install or reconfigure the service from those saved values.

The browser session uses a Secure, HttpOnly, SameSite Strict cookie. The gateway accepts state-changing requests only from the configured origin and requires a per-session CSRF token. API and login requests are rate limited. The listener must stay on loopback unless you explicitly pass `-allow-remote`; use that option only behind a TLS reverse proxy, set `-origin` to the public HTTPS origin, and configure the proxy to preserve the browser Host header. For an installed service, pass `-allow-remote` to `ccctl install gateway`. Do not expose the Owner API Unix socket or serve the gateway directly on a public interface.

## Permissions and use cases

| Role | Permissions |
|---|---|
| viewer | Read devices, command status, history, and capabilities |
| operator | Viewer access, submit commands, and cancel queued commands |
| administrator | All gateway permissions, including enrollment approval, device revocation, capability grants, account management, pairing tokens, backups, and audit records |

The application layer checks a permission before each Owner API call. Enrollment approval, device revocation, capability grants and revocations, pairing token creation, backup creation, and principal revocation require an explicit confirmation argument. Owner API mutations write requested and final outcome records to the gateway audit file before returning; principal and session changes are also audited. The audit file retains the most recent 10,000 records.

Command submission follows the coordinator's existing asynchronous behavior. Callers submit a command, then use the returned command ID to inspect its status and result. The application exposes device listing and inspection, peer listing, capabilities, history, cancellation, enrollment approval and revocation, capability grants, pairing token creation, backups, and local principal management.

## Interface adapter requirements

The gateway process has access to the local Owner API socket, so the process itself is trusted host software. Interface adapters call the gateway `Application` use cases; they do not receive or invoke the Owner socket client directly. The Owner API remains on its Unix socket and must not be published.

The Web interface polls for command and device updates because the coordinator does not yet provide an event subscription API.
