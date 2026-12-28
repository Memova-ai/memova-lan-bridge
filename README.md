# memova-lan-bridge

Single-binary Go bridge (CLI + stdio MCP) and Agent Skill for reading Memova Local data directly from an iPhone over encrypted local Wi-Fi (TLS 1.3 + certificate pinning + mutual HMAC pairing).

## Commands

- `memova-lan discover` — browse `_memova-lan._tcp` on the local Wi-Fi network
- `memova-lan pair [--host IP --port PORT]` — interactively pair using the 16-char code on the phone (stored in macOS Keychain)
- `memova-lan status [--live]` — inspect local cache and optional live phone status
- `memova-lan sync` — pull a read-only snapshot atomically into local SQLite (FTS5)
- `memova-lan search <query> [--kind ...] [--day YYYY-MM-DD]` — offline search
- `memova-lan read <record-id>` — read full cached record offline
- `memova-lan assets [--recording-id ...]` — list audio manifest and local download state
- `memova-lan fetch-asset <asset-id>` — on-demand HTTP `Range` resumable download with SHA-256 verification
- `memova-lan mcp` — start stdio MCP Server exposing all 7 read-only tools

## Build

```sh
CGO_ENABLED=0 go build -o memova-lan ./cmd/memova-lan
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o memova-lan-windows.exe ./cmd/memova-lan
```
