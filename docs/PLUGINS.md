# Writing a plugin

A plugin is two files in one folder: a manifest (`anything.json`) and the program it names.

```json
{
  "name": "system.memory",
  "version": 1,
  "description": "Show memory use",
  "risk": "read",
  "options": [{"name": "unit", "required": false}],
  "program": "memory.sh",
  "interpreter": ["/bin/sh"]
}
```

- `program` is a file name in the same folder. `interpreter` is optional.
- The program receives the options as a JSON object on standard input, for example `{"device":"laptop","unit":"mb"}`. Treat every value as untrusted text.
- Standard output is the result. A non-zero exit means failure. Output is cut at 256 KiB and a run at 5 minutes.
- `risk` must be `read` to run. That is your claim; nothing checks what the program really does.

## Use it
```
go run ./cmd/ccctl agent -plugins PATH_TO_FOLDER
go run ./cmd/ccctl admin capabilities DEVICE
go run ./cmd/ccctl admin grant DEVICE system.memory
```
Restart the agent after any change. If the program or manifest changes, grant it again.

## Security
Anyone who can write to the folder can run code as the agent. On Linux the agent refuses group- or world-writable files (`chmod 755` the folder, `644` manifests). On Windows it cannot check, so keep the folder where only you or administrators can write. A script's other files are not covered by the hash.

## Windows process list
```
go run ./cmd/ccctl agent -plugins examples\plugins\windows
```
The manifest runs PowerShell with `-ExecutionPolicy Bypass` for this script only.
