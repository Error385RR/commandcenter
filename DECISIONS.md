# Decisions and departures from the design

| # | Decision | Why | Revisit when |
|---|---|---|---|
| 1 | Commands are `<domain> <operation>`; the unused `Resource` field is removed | Matches the parser and most spec examples | A command needs a third word |
| 2 | Offline default is `reject`; `-offline queue` is available; TTL is 5 minutes | Old commands should not run unexpectedly | Per-command policy is needed |
| 3 | Added `ACCEPTED` to `SUCCEEDED` | A fast command need not report progress | Never, probably |
| 4 | `UNKNOWN` is terminal and set when the agent cannot tell whether a command finished | Re-running could repeat an action | Manual resolution is added |
| 5 | The agent polls over HTTPS once a second | Outbound only, standard library, easy to debug | Latency matters |
| 6 | The owner API is a Unix socket; agents use TLS 1.3 with client certificates | File permissions control owner access, and no owner port exists | Another program needs TCP, which would need tokens |
| 7 | Unfinished commands are redelivered; the agent journal stops them running twice | One mechanism covers lost replies and restarts | Commands run concurrently |
| 8 | One `records` table holding JSON, replacing the `commands` table | The data model is still changing | You need to query by field. Old `commands` tables are left unused |
| 9 | `device list` and `device status` are answered by the coordinator | It already holds that data | Agents have live data worth asking for |
| 10 | Agents offer only the read-only `system.status`, `process.list`, `files.search` | No destructive actions yet | You want one, with confirmation |
| 11 | Own small CA; agents pin its fingerprint and the owner approves each key fingerprint | No public CA or domain needed | Certificates near their one-year expiry |
| 12 | Grants are per device and capability, and empty by default | Approval alone should allow nothing | Several users are added |
| 13 | The device ID comes from the certificate, never from the request | A device cannot act as another | Never |
| 14 | `files.search` matches names inside one `-root` folder, and is off without it | Smallest useful file access | Content search or transfer is needed |
| 15 | Pairing tokens are single-use, last 10 minutes and are not persisted | Less to steal | Never, probably |
| 16 | One port, 27465, for agent TLS (TCP) and discovery (UDP), changed with `-port` | A fixed port keeps agents and coordinator in step | It clashes with another program |
| 17 | Discovery only finds the address. Token-free enrollment is accepted only during an owner-opened, in-memory request window, and still needs the CA pin plus explicit approval | No unsolicited pending requests outside that short window | Never, probably |
| 18 | Coordinator certificates use the fixed name `coordinator`; `-host` is removed | The IP can change, and VPN addresses work | Several coordinators share one CA |
| 19 | A join string carries CA fingerprint, token and port | One value to copy. It contains the token, so treat it as a secret | Never, probably |
| 20 | Agents describe capabilities in manifests; each is declared once with its handler | A new capability needs no coordinator change | Never, probably |
| 21 | A grant stores the hash of the definition and lapses if it changes | The owner approves what they saw | Upgrades become tedious |
| 22 | `device.*` is built in and reserved; only `read` risk can run | The risk label is the agent's claim, and there is no confirmation step yet | Confirmation is added |
| 23 | Definitions are kept per device; options are checked after the target is known | Two agents may differ | Never, probably |
| 24 | The `system`, `process` and `files` entries in the command registry are no longer used by the running system | Kept so your parser and coordinator tests still pass | You retire those tests |
| 25 | Manifests are not signed | They arrive over mTLS from an approved device | Manifests are relayed by a third party |
| 26 | Lost link or coordinator restart moves accepted work to `RECOVERY_REQUIRED`; reconnecting reconciles it through the journal | The coordinator should not claim a command is running when it cannot tell | Never, probably |
| 27 | Revoking closes the device's open commands | It can never report on them | Never, probably |
| 28 | Commands run for at most 5 minutes, output is cut at 256 KiB, heartbeats continue | A slow or noisy command must not jam the agent | A capability needs longer |
| 29 | API paths start with `/v1` | Lets later changes avoid breaking clients | A breaking change is needed |
| 30 | Linux coordinator and gateway services use systemd or runit; Windows supports the agent through Service Control Manager | Keeps the Owner API on a local Unix socket and gives Windows agents a native service host | The Owner API gains a secure Windows transport |
| 31 | The unified executable and owner CLI are named `ccctl` | One installable command covers all roles | Never, probably |
| 32 | Plugins are a JSON manifest plus a program in a local folder, loaded at start | New capabilities need no rebuild | Hot reload is wanted |
| 33 | Options reach plugins as JSON on standard input | No argument or shell injection from the coordinator side | Never, probably |
| 34 | A plugin's program hash is part of its definition | Editing the program lapses the grant | Never, probably |
| 35 | The built-in `process.list` exists only on Linux | Windows supplies it as a plugin | A native Windows version is written |
| 36 | An agent keeps searching at startup instead of exiting | It may boot before the coordinator | Never, probably |
| 37 | Finished commands are kept 30 days, journal entries 90; interrupted commands become `UNKNOWN` after 30 | Bounds growth without risking a second run | Retention needs to differ per command |
| 38 | Schema version in `PRAGMA user_version`; a newer database is refused | Safe future changes | Never, probably |
| 39 | Backups contain the database and CA, inside the state folder | The service can write nowhere else, and each is useless without the other | Off-machine backup is wanted |

## Not done
- Coordinator and gateway services remain Linux-only because the Owner API uses a Unix socket.
- Certificate renewal. Server and device certificates last one year.
- `process.terminate`, `files.transfer`, `system.shutdown`.
- An agent runs one command at a time.
- Only queued commands can be cancelled. Records are still JSON in one table.
- A real runit installation and multi-machine network setup have not been exercised in this environment.

## Verification
- Windows Go tests and vet have passed with the repository's declared dependencies.
- Linux and runit behavior is covered by cross-builds and generated service tests; it still needs runtime verification on a Linux host.
