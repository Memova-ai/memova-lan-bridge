# memova-lan-bridge

Single-binary Go bridge (CLI + stdio MCP), conversational Agent Skill, and on-demand local audio analysis (SenseVoice + pyannote diarization + CamPlus voiceprint matching) for Memova Local over encrypted local Wi-Fi.

## Quick Setup (Skill)

```sh
bash skill/scripts/setup.sh install
```

Builds and installs `~/.memova-lan/bin/memova-lan` (`CGO_ENABLED=0`) from source when Go and this repository are present, or automatically downloads and SHA-256-verifies the latest prebuilt binary from GitHub Releases when Go is not installed.

## Local Audio Analysis (On-Demand)

```sh
bash skill/scripts/audio_setup.sh check
bash skill/scripts/audio_setup.sh install
~/.memova-lan/audio-venv/bin/python skill/scripts/audio_analyze.py --recording-id <id>
```

Supports multi-part hourly recordings, `--no-diarize`, optional `--voiceprint <sample.m4a|vector.json>`, and optional `--engine mlx-whisper`. Writes independent `transcript.md` + `result.json` derivatives without modifying source data.

## Commands

- `memova-lan discover` — browse `_memova-lan._tcp` on the local Wi-Fi network
- `memova-lan pair-window [--host IP --port PORT]` — open a native macOS pairing dialog to enter the 8-char code locally (plaintext, no spaces/hyphens needed; never enters chat history; stored in macOS Keychain)
- `memova-lan pair [--host IP --port PORT]` — interactive terminal pairing fallback (hidden input)
- `memova-lan status [--live]` — inspect local cache and optional live phone status
- `memova-lan sync` — pull a read-only snapshot atomically into local SQLite (FTS5): syncs **text records + lightweight audio index only** (0 audio bytes downloaded; `downloaded_asset_count` stays 0 until fetched on demand)
- `memova-lan search <query> [--kind ...] [--day YYYY-MM-DD]` — offline search
- `memova-lan read <record-id>` — read full cached record offline
- `memova-lan assets [--recording-id ...] [--day YYYY-MM-DD] [--kind hourly|phone_meeting]` — list audio manifest and local download state
- `memova-lan fetch-asset <asset-id...>` — on-demand HTTP `Range` resumable download with `X-Content-SHA256` verification (multiple IDs share one snapshot lease)
- `memova-lan clear-audio` — delete locally downloaded audio files and staging artifacts while keeping text records and the audio index
- `memova-lan mcp` — start stdio MCP Server exposing all 8 read-only tools (including `memova_lan_pair_window`)

## Build

```sh
CGO_ENABLED=0 go build -o ~/.memova-lan/bin/memova-lan ./cmd/memova-lan
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o memova-lan-windows.exe ./cmd/memova-lan
```
