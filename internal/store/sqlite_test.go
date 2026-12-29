package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
)

func TestStoreCommitSearchReadAndAssets(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	day := "2026-12-28"
	recs := []protocol.Record{
		{ID: "tr:m1", Kind: "meeting_transcript", ArchiveDay: day, Title: "Q1 Pricing Review", BodyText: "Launch Pro plan at $19/month", PayloadJSON: "{}", ContentHash: "h1"},
		{ID: "evt:e1", Kind: "event", ArchiveDay: day, Title: "Coffee Break", BodyText: "Remember to buy coffee beans", PayloadJSON: "{}", ContentHash: "h2"},
	}
	assets := []protocol.Asset{
		{AssetID: "m1__0", RecordingID: "m1", RecordingKind: "phone_meeting", ArchiveDay: day, PartIndex: 0, PartCount: 1, Filename: "m1.m4a", MimeType: "audio/mp4", SizeBytes: 1234, SHA256: "abc"},
	}
	if err := s.CommitSnapshot(SyncMeta{DeviceID: "d1", DeviceName: "iPhone", Scope: "text_audio", SnapshotID: "s1", SnapshotAt: "2026-12-28T01:00:00Z"}, recs, assets); err != nil {
		t.Fatal(err)
	}

	meta, err := s.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.RecordCount != 2 || meta.AssetCount != 1 || meta.DownloadedAssetCount != 0 || meta.AudioSyncMode != "on_demand_index_only" || meta.SyncedAt == "" {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	found, err := s.Search("Pricing", "", day, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "tr:m1" {
		t.Fatalf("unexpected search results: %+v", found)
	}

	read, err := s.ReadRecord("evt:e1")
	if err != nil || read == nil || read.Title != "Coffee Break" {
		t.Fatalf("unexpected read result: %+v err=%v", read, err)
	}

	listed, err := s.ListAssets("m1", "", "", 10)
	if err != nil || len(listed) != 1 || listed[0].Downloaded {
		t.Fatalf("unexpected assets list: %+v err=%v", listed, err)
	}
	byDayKind, err := s.ListAssets("", day, "phone_meeting", 10)
	if err != nil || len(byDayKind) != 1 {
		t.Fatalf("expected 1 asset for day+kind filter, got %+v err=%v", byDayKind, err)
	}
	emptyKind, err := s.ListAssets("", day, "hourly", 10)
	if err != nil || len(emptyKind) != 0 {
		t.Fatalf("expected 0 hourly assets, got %+v err=%v", emptyKind, err)
	}

	fakePath := filepath.Join(s.AssetsDir(), "m1.m4a")
	if err := os.WriteFile(fakePath, []byte("audio-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkAssetDownloaded("m1__0", fakePath, "abc"); err != nil {
		t.Fatal(err)
	}
	meta, err = s.Meta()
	if err != nil || meta.DownloadedAssetCount != 1 {
		t.Fatalf("expected downloaded_asset_count=1, got %+v err=%v", meta, err)
	}

	removed, freed, err := s.ClearDownloadedAudio()
	if err != nil || removed != 1 || freed != int64(len("audio-bytes")) {
		t.Fatalf("unexpected clear-audio result: removed=%d freed=%d err=%v", removed, freed, err)
	}
	if _, err := os.Stat(fakePath); !os.IsNotExist(err) {
		t.Fatalf("expected downloaded audio file removed, stat err=%v", err)
	}
	meta, err = s.Meta()
	if err != nil || meta.DownloadedAssetCount != 0 || meta.AssetCount != 1 || meta.RecordCount != 2 {
		t.Fatalf("expected index and records preserved after clear-audio, got %+v err=%v", meta, err)
	}
}

func TestTextDowngradePrunesUndownloadedAssetsOnly(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	day := "2026-12-28"
	assets := []protocol.Asset{
		{AssetID: "a1", RecordingID: "r1", RecordingKind: "phone_meeting", ArchiveDay: day, PartIndex: 0, PartCount: 1, Filename: "a1.m4a", MimeType: "audio/mp4", SizeBytes: 5, SHA256: ""},
		{AssetID: "a2", RecordingID: "r2", RecordingKind: "phone_meeting", ArchiveDay: day, PartIndex: 0, PartCount: 1, Filename: "a2.m4a", MimeType: "audio/mp4", SizeBytes: 5, SHA256: ""},
	}
	if err := s.CommitSnapshot(SyncMeta{DeviceID: "d1", DeviceName: "iPhone", Scope: protocol.ScopeAll, SnapshotID: "s1", SnapshotAt: "2026-12-28T01:00:00Z"}, nil, assets); err != nil {
		t.Fatal(err)
	}

	// Physically download only a1 (with lazy SHA-256 populated at download time).
	localA1 := filepath.Join(s.AssetsDir(), "a1.m4a")
	if err := os.WriteFile(localA1, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	shaA1 := protocol.SHA256Hex([]byte("hello"))
	if err := s.MarkAssetDownloaded("a1", localA1, shaA1); err != nil {
		t.Fatal(err)
	}

	// Sync again under text-only scope -> a2 must be pruned, a1 retained with verified sha256.
	if err := s.CommitSnapshot(SyncMeta{DeviceID: "d1", DeviceName: "iPhone", Scope: protocol.ScopeText, SnapshotID: "s2", SnapshotAt: "2026-12-28T02:00:00Z"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	meta, err := s.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.AssetCount != 1 {
		t.Fatalf("expected 1 retained downloaded asset after text downgrade, got %d", meta.AssetCount)
	}
	kept, err := s.GetAsset("a1")
	if err != nil || kept == nil || !kept.Downloaded || kept.SHA256 != shaA1 {
		t.Fatalf("expected downloaded a1 with sha256 %s, got %+v err=%v", shaA1, kept, err)
	}
	removed, err := s.GetAsset("a2")
	if err != nil || removed != nil {
		t.Fatalf("expected undownloaded a2 to be pruned, got %+v err=%v", removed, err)
	}
}
