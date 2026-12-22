# Plugin Protocol v1 (P4-2)

Process-external plugin sidecars speak newline-delimited JSON-RPC 2.0 over
stdio. The protocol is **independent of the remote protocol**
(`remote-protocol.md`): plugins are host-local sidecars spawned by the IDE,
never tunneled through `gide-server`. Cortado speaks protocol version 1; a
sidecar that answers with a different version is rejected at handshake and
never contributes commands.

## Transport

- One `stdin`/`stdout` pair per sidecar process. `stderr` is inherited (the
  sidecar's own diagnostics land in the user's terminal log).
- Framing: one JSON message per line (newline-delimited). Blank lines are
  ignored. The reader enforces a 256 KiB line cap (`MaxLineBytes` = 4x
  `MaxOutputBytes`, covering JSON escaping inflation on truncated
  output) so a hostile sidecar cannot grow host memory without bound; a
  line past the cap kills the sidecar (protocol violation). A final line
  without a trailing newline is accepted (the sidecar may exit right
  after writing it).

Replies echo a `plugin.*` method name alongside the standard JSON-RPC
`id`/params fields; the reply's `params` carries the result payload. The
host matches replies by `id` only (a reply with an unknown id is ignored,
e.g. a late arrival after a sidecar restart).

## Handshake

1. Host spawns the registry-declared command with its declared `args` and
   `env`, then sends:

   ```json
   {"jsonrpc":"2.0","id":1,"method":"host.hello",
    "params":{"protocolVersion":1,"app":"gide"}}
   ```

2. Sidecar replies with version info:

   ```json
   {"jsonrpc":"2.0","id":1,"method":"plugin.hello",
    "params":{"protocolVersion":1,"name":"my-plugin"}}
   ```

   A mismatched `protocolVersion` fails the handshake: the sidecar is
   stopped and contributes nothing (the host also kills a sidecar that
   never answers within 10 s, so startup is never hostage to a sidecar).
3. Sidecar then sends its contributions unprompted:

   ```json
   {"jsonrpc":"2.0","method":"plugin.contributions",
    "params":{"commands":[
      {"id":"deploy","title":"Deploy to Prod","detail":"staging first"},
      {"id":"logs","title":"Tail Logs"}
    ]}}
   ```

   Invalid contributions (unknown fields, empty/oversized id or title,
   duplicate ids inside one set, more than 128 commands) are rejected: the
   sidecar contributes nothing. On success the commands appear in Search
   Everywhere under the `plugin` category immediately (hot contribution,
   no restart). Later `plugin.contributions` from a live sidecar replace
   its previous set (hot reload).

## Executing a command

```json
{"jsonrpc":"2.0","id":2,"method":"host.execute",
 "params":{"commandID":"deploy"}}
{"jsonrpc":"2.0","id":2,"method":"plugin.execute",
 "params":{"ok":true,"output":"deployed","truncated":false}}
```

- `output` is capped at 64 KiB (`MaxOutputBytes`); longer output is
  truncated and the result carries `truncated: true`.
- A sidecar that dies while a request is pending fails the request with
  `ErrSidecarDisconnected`; a dead sidecar's contributions are dropped
  (commands disappear from Search Everywhere) and a later `host.execute`
  for them reports `ErrCommandNotFound`.

## Shutdown

```json
{"jsonrpc":"2.0","method":"host.shutdown"}
```

A notification (no reply required). `Runtime.Close` sends it to every
sidecar, waits a brief grace, then stops the process regardless — EOF on
stdout is treated as shutdown as well.

## What a plugin cannot do (v1)

- No workspace/filesystem access: commands receive no paths. Anything a
  plugin needs from the workspace must be passed via registry `env` at
  spawn (visible in `.gide/extensions.json`).
- No new UI surfaces: contributions are commands only. No keybinding hooks,
  no panels, no editor overlays, no debug/build/run integration.
- No URL-based transports: the registry accepts commands, not endpoints.
- Protocol upgrades require a version bump; contributions from a
  mismatched sidecar are refused, never interpreted.