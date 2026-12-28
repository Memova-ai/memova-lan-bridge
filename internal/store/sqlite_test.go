package store

import (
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
	if err := s.CommitSnapshot(SyncMeta{DeviceID: "d1", DeviceName: "iPhone", Scope: "text_audio", SnapshotID: "s1", SnapshotAt: "2026-12-28T01:00:00Z"}, recs, assets, true); err != nil {
		t.Fatal(err)
	}

	meta, err := s.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.RecordCount != 2 || meta.AssetCount != 1 || meta.SyncedAt == "" {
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

	listed, err := s.ListAssets("m1", 10)
	if err != nil || len(listed) != 1 || listed[0].Downloaded {
		t.Fatalf("unexpected assets list: %+v err=%v", listed, err)
	}

	fakePath := filepath.Join(s.AssetsDir(), "m1.m4a")
	_ = s.MarkAssetDownloaded("m1__0", fakePath, "abc")
}
