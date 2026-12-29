package mcp

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
	"github.com/Memova-ai/memova-lan-bridge/internal/store"
)

func TestMCPStdioInitializeListAndSearch(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	_ = s.CommitSnapshot(store.SyncMeta{DeviceID: "d1", DeviceName: "iPhone", Scope: "text_audio", SnapshotID: "s1", SnapshotAt: "2026-12-28T01:00:00Z"},
		[]protocol.Record{{ID: "tr:1", Kind: "meeting_transcript", ArchiveDay: "2026-12-28", Title: "Launch Plan", BodyText: "Wi-Fi sync MVP ready", PayloadJSON: "{}", ContentHash: "c1"}},
		nil)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memova_lan_search","arguments":{"query":"Wi-Fi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"memova_lan_read","arguments":{"id":"tr:1"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeStdio(Config{Profile: "default", Store: s}, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC responses (no response for notification), got %d:\n%s", len(lines), out.String())
	}

	var listResp struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Result.Tools) != 8 {
		t.Fatalf("expected 8 tools, got %d", len(listResp.Result.Tools))
	}
	foundPairWindow := false
	foundSyncGuard := false
	foundFetchGuard := false
	for _, tool := range listResp.Result.Tools {
		desc, _ := tool["description"].(string)
		if tool["name"] == "memova_lan_pair_window" {
			foundPairWindow = true
			schema, _ := tool["inputSchema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			if _, hasCode := props["code"]; hasCode {
				t.Fatal("memova_lan_pair_window must never accept pairing code as a tool argument")
			}
		}
		if tool["name"] == "memova_lan_sync" && strings.Contains(desc, "NEVER bulk-download") {
			foundSyncGuard = true
		}
		if tool["name"] == "memova_lan_fetch_asset" && strings.Contains(desc, "NEVER loop over all assets") {
			foundFetchGuard = true
		}
	}
	if !foundPairWindow {
		t.Fatal("expected memova_lan_pair_window in tools/list")
	}
	if !foundSyncGuard || !foundFetchGuard {
		t.Fatalf("expected on-demand audio guardrails in MCP tool descriptions (sync=%v fetch=%v)", foundSyncGuard, foundFetchGuard)
	}

	if !strings.Contains(lines[2], "Launch Plan") {
		t.Fatalf("expected search result in line 3, got: %s", lines[2])
	}
	if !strings.Contains(lines[3], "Wi-Fi sync MVP ready") {
		t.Fatalf("expected full record in line 4, got: %s", lines[3])
	}
}
