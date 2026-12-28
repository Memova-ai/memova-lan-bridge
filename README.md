# memova-lan-bridge

Single-binary Go bridge (CLI + stdio MCP) and conversational Agent Skill for reading Memova Local data directly from an iPhone over encrypted local Wi-Fi (TLS 1.3 + certificate pinning + mutual HMAC pairing).

## Quick Setup (Skill)

```sh
bash skill/scripts/setup.sh install
```

Builds and installs `~/.memova-lan/bin/memova-lan` (`CGO_ENABLED=0`).

## Commands

- `memova-lan discover` — browse `_memova-lan._tcp` on the local Wi-Fi network
- `memova-lan pair-window [--host IP --port PORT]` — open a native macOS password dialog to enter the 16-char code locally (never enters chat history; stored in macOS Keychain)
- `memova-lan pair [--host IP --port PORT]` — interactive terminal pairing fallback (hidden input)
- `memova-lan status [--live]` — inspect local cache and optional live phone status
- `memova-lan sync` — pull a read-only snapshot atomically into local SQLite (FTS5); prunes undownloaded audio entries when downgraded to `text` scope
- `memova-lan search <query> [--kind ...] [--day YYYY-MM-DD]` — offline search
- `memova-lan read <record-id>` — read full cached record offline
- `memova-lan assets [--recording-id ...]` — list audio manifest and local download state
- `memova-lan fetch-asset <asset-id>` — on-demand HTTP `Range` resumable download with `X-Content-SHA256` verification
- `memova-lan mcp` — start stdio MCP Server exposing all 8 read-only tools (including `memova_lan_pair_window`)

## Build

```sh
CGO_ENABLED=0 go build -o ~/.memova-lan/bin/memova-lan ./cmd/memova-lan
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o memova-lan-windows.exe ./cmd/memova-lan
```
