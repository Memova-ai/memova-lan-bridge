package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
	_ "modernc.org/sqlite"
)

type SyncMeta struct {
	DeviceID             string `json:"device_id,omitempty"`
	DeviceName           string `json:"device_name,omitempty"`
	Scope                string `json:"scope,omitempty"`
	SnapshotID           string `json:"snapshot_id,omitempty"`
	SnapshotAt           string `json:"snapshot_at,omitempty"`
	SyncedAt             string `json:"synced_at,omitempty"`
	RecordCount          int    `json:"record_count"`
	AssetCount           int    `json:"asset_count"`
	DownloadedAssetCount int    `json:"downloaded_asset_count"`
	AudioSyncMode        string `json:"audio_sync_mode,omitempty"`
}

type AssetStatus struct {
	protocol.Asset
	Downloaded bool   `json:"downloaded"`
	LocalPath  string `json:"local_path,omitempty"`
}

type Store struct {
	db      *sql.DB
	rootDir string
}

func Open(rootDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(rootDir, "assets"), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(rootDir, "staging"), 0o700); err != nil {
		return nil, err
	}
	dbPath := filepath.Join(rootDir, "library.sqlite")
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, rootDir: rootDir}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) RootDir() string { return s.rootDir }
func (s *Store) AssetsDir() string { return filepath.Join(s.rootDir, "assets") }
func (s *Store) StagingDir() string { return filepath.Join(s.rootDir, "staging") }

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS sync_meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS records (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	archive_day TEXT NOT NULL,
	title TEXT NOT NULL,
	created_at TEXT,
	time_zone TEXT,
	body_text TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	content_hash TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_records_day ON records(archive_day);
CREATE INDEX IF NOT EXISTS idx_records_kind ON records(kind);

CREATE VIRTUAL TABLE IF NOT EXISTS records_fts USING fts5(
	id UNINDEXED,
	kind,
	archive_day,
	title,
	body_text,
	tokenize = 'unicode61'
);

CREATE TABLE IF NOT EXISTS assets (
	asset_id TEXT PRIMARY KEY,
	recording_id TEXT NOT NULL,
	recording_kind TEXT NOT NULL,
	archive_day TEXT NOT NULL,
	part_index INTEGER NOT NULL,
	part_count INTEGER NOT NULL,
	filename TEXT NOT NULL,
	mime_type TEXT NOT NULL,
	size_bytes INTEGER NOT NULL,
	sha256 TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS downloaded_assets (
	asset_id TEXT PRIMARY KEY,
	local_path TEXT NOT NULL,
	sha256 TEXT NOT NULL,
	downloaded_at TEXT NOT NULL
);
`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) CommitSnapshot(meta SyncMeta, records []protocol.Record, assets []protocol.Asset) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM records`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM records_fts`); err != nil {
		return err
	}

	recStmt, err := tx.Prepare(`INSERT INTO records (id, kind, archive_day, title, created_at, time_zone, body_text, payload_json, content_hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer recStmt.Close()

	ftsStmt, err := tx.Prepare(`INSERT INTO records_fts (id, kind, archive_day, title, body_text) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ftsStmt.Close()

	for _, r := range records {
		if _, err := recStmt.Exec(r.ID, r.Kind, r.ArchiveDay, r.Title, r.CreatedAt, r.TimeZone, r.BodyText, r.PayloadJSON, r.ContentHash); err != nil {
			return err
		}
		if _, err := ftsStmt.Exec(r.ID, r.Kind, r.ArchiveDay, r.Title, r.BodyText); err != nil {
			return err
		}
	}

	if meta.Scope == protocol.ScopeAll {
		if _, err := tx.Exec(`DELETE FROM assets`); err != nil {
			return err
		}
		assetStmt, err := tx.Prepare(`INSERT INTO assets (asset_id, recording_id, recording_kind, archive_day, part_index, part_count, filename, mime_type, size_bytes, sha256) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		defer assetStmt.Close()
		for _, a := range assets {
			if _, err := assetStmt.Exec(a.AssetID, a.RecordingID, a.RecordingKind, a.ArchiveDay, a.PartIndex, a.PartCount, a.Filename, a.MimeType, a.SizeBytes, a.SHA256); err != nil {
				return err
			}
		}
	} else {
		// Downgraded to text-only: remove stale undownloaded manifest rows, keep only files physically present offline.
		dlRows, err := tx.Query(`SELECT asset_id, local_path FROM downloaded_assets`)
		if err != nil {
			return err
		}
		var staleIDs []string
		for dlRows.Next() {
			var aid, lp string
			if err := dlRows.Scan(&aid, &lp); err == nil {
				if _, statErr := os.Stat(lp); statErr != nil {
					staleIDs = append(staleIDs, aid)
				}
			}
		}
		_ = dlRows.Close()
		for _, aid := range staleIDs {
			if _, err := tx.Exec(`DELETE FROM downloaded_assets WHERE asset_id = ?`, aid); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM assets WHERE asset_id NOT IN (SELECT asset_id FROM downloaded_assets)`); err != nil {
			return err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	metaPairs := map[string]string{
		"device_id":   meta.DeviceID,
		"device_name": meta.DeviceName,
		"scope":       meta.Scope,
		"snapshot_id": meta.SnapshotID,
		"snapshot_at": meta.SnapshotAt,
		"synced_at":   now,
	}
	for k, v := range metaPairs {
		if _, err := tx.Exec(`INSERT INTO sync_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) Meta() (SyncMeta, error) {
	var m SyncMeta
	rows, err := s.db.Query(`SELECT key, value FROM sync_meta`)
	if err != nil {
		return m, err
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return m, err
		}
		switch k {
		case "device_id":
			m.DeviceID = v
		case "device_name":
			m.DeviceName = v
		case "scope":
			m.Scope = v
		case "snapshot_id":
			m.SnapshotID = v
		case "snapshot_at":
			m.SnapshotAt = v
		case "synced_at":
			m.SyncedAt = v
		}
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM records`).Scan(&m.RecordCount)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM assets`).Scan(&m.AssetCount)
	if dlRows, err := s.db.Query(`SELECT local_path FROM downloaded_assets`); err == nil {
		for dlRows.Next() {
			var lp string
			if err := dlRows.Scan(&lp); err == nil {
				if _, statErr := os.Stat(lp); statErr == nil {
					m.DownloadedAssetCount++
				}
			}
		}
		_ = dlRows.Close()
	}
	if m.SyncedAt != "" {
		m.AudioSyncMode = "on_demand_index_only"
	}
	return m, nil
}

// ClearDownloadedAudio removes locally downloaded audio files and staging artifacts
// while keeping all synced text records and the lightweight audio directory index intact.
func (s *Store) ClearDownloadedAudio() (int, int64, error) {
	removedFiles := 0
	var freedBytes int64
	assetsDir := filepath.Clean(s.AssetsDir())
	stagingDir := filepath.Clean(s.StagingDir())

	removeDirFiles := func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			full := filepath.Join(dir, entry.Name())
			if info, err := entry.Info(); err == nil {
				freedBytes += info.Size()
			}
			if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
				return err
			}
			removedFiles++
		}
		return nil
	}

	if err := removeDirFiles(assetsDir); err != nil {
		return removedFiles, freedBytes, err
	}
	if err := removeDirFiles(stagingDir); err != nil {
		return removedFiles, freedBytes, err
	}
	if _, err := s.db.Exec(`DELETE FROM downloaded_assets`); err != nil {
		return removedFiles, freedBytes, err
	}
	return removedFiles, freedBytes, nil
}

func (s *Store) Search(query, kind, day string, limit int) ([]protocol.Record, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	trimmed := strings.TrimSpace(query)
	var args []any
	var where []string

	var sqlQuery string
	if trimmed != "" {
		// Combine FTS5 match OR substring fallback so CJK partial queries always work reliably.
		like := "%" + trimmed + "%"
		sqlQuery = `SELECT r.id, r.kind, r.archive_day, r.title, r.created_at, r.time_zone, r.body_text, r.payload_json, r.content_hash
		            FROM records r
		            WHERE (r.title LIKE ? OR r.body_text LIKE ? OR r.id IN (SELECT id FROM records_fts WHERE records_fts MATCH ?))`
		args = append(args, like, like, ftsEscape(trimmed))
	} else {
		sqlQuery = `SELECT r.id, r.kind, r.archive_day, r.title, r.created_at, r.time_zone, r.body_text, r.payload_json, r.content_hash
		            FROM records r WHERE 1=1`
	}
	if kind != "" {
		where = append(where, "r.kind = ?")
		args = append(args, kind)
	}
	if day != "" {
		where = append(where, "r.archive_day = ?")
		args = append(args, day)
	}
	if len(where) > 0 {
		sqlQuery += " AND " + strings.Join(where, " AND ")
	}
	sqlQuery += " ORDER BY r.archive_day DESC, r.created_at DESC, r.id ASC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.Query(sqlQuery, args...)
	if err != nil {
		// Fallback to pure LIKE query if FTS syntax choked on punctuation
		if trimmed != "" {
			return s.searchLikeOnly(trimmed, kind, day, limit)
		}
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

func (s *Store) searchLikeOnly(query, kind, day string, limit int) ([]protocol.Record, error) {
	like := "%" + query + "%"
	sqlQuery := `SELECT r.id, r.kind, r.archive_day, r.title, r.created_at, r.time_zone, r.body_text, r.payload_json, r.content_hash
	             FROM records r WHERE (r.title LIKE ? OR r.body_text LIKE ?)`
	args := []any{like, like}
	if kind != "" {
		sqlQuery += " AND r.kind = ?"
		args = append(args, kind)
	}
	if day != "" {
		sqlQuery += " AND r.archive_day = ?"
		args = append(args, day)
	}
	sqlQuery += " ORDER BY r.archive_day DESC, r.created_at DESC, r.id ASC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.Query(sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRecords(rows)
}

func (s *Store) ReadRecord(id string) (*protocol.Record, error) {
	row := s.db.QueryRow(`SELECT id, kind, archive_day, title, created_at, time_zone, body_text, payload_json, content_hash FROM records WHERE id = ?`, id)
	var r protocol.Record
	var created, tz sql.NullString
	if err := row.Scan(&r.ID, &r.Kind, &r.ArchiveDay, &r.Title, &created, &tz, &r.BodyText, &r.PayloadJSON, &r.ContentHash); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if created.Valid {
		r.CreatedAt = &created.String
	}
	if tz.Valid {
		r.TimeZone = &tz.String
	}
	return &r, nil
}

func (s *Store) ListAssets(recordingID, day, recordingKind string, limit int) ([]AssetStatus, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT a.asset_id, a.recording_id, a.recording_kind, a.archive_day, a.part_index, a.part_count, a.filename, a.mime_type, a.size_bytes, COALESCE(NULLIF(d.sha256, ''), a.sha256), d.local_path
	      FROM assets a
	      LEFT JOIN downloaded_assets d ON d.asset_id = a.asset_id`
	var where []string
	var args []any
	if recordingID != "" {
		where = append(where, `a.recording_id = ?`)
		args = append(args, recordingID)
	}
	if day != "" {
		where = append(where, `a.archive_day = ?`)
		args = append(args, day)
	}
	if recordingKind != "" {
		where = append(where, `a.recording_kind = ?`)
		args = append(args, recordingKind)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY a.archive_day DESC, a.recording_id ASC, a.part_index ASC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []AssetStatus
	for rows.Next() {
		var a AssetStatus
		var localPath sql.NullString
		if err := rows.Scan(&a.AssetID, &a.RecordingID, &a.RecordingKind, &a.ArchiveDay, &a.PartIndex, &a.PartCount, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &localPath); err != nil {
			return nil, err
		}
		if localPath.Valid {
			if _, err := os.Stat(localPath.String); err == nil {
				a.Downloaded = true
				a.LocalPath = localPath.String
			}
		}
		list = append(list, a)
	}
	return list, nil
}

func (s *Store) GetAsset(assetID string) (*AssetStatus, error) {
	row := s.db.QueryRow(`SELECT a.asset_id, a.recording_id, a.recording_kind, a.archive_day, a.part_index, a.part_count, a.filename, a.mime_type, a.size_bytes, COALESCE(NULLIF(d.sha256, ''), a.sha256), d.local_path
	      FROM assets a LEFT JOIN downloaded_assets d ON d.asset_id = a.asset_id WHERE a.asset_id = ?`, assetID)
	var a AssetStatus
	var localPath sql.NullString
	if err := row.Scan(&a.AssetID, &a.RecordingID, &a.RecordingKind, &a.ArchiveDay, &a.PartIndex, &a.PartCount, &a.Filename, &a.MimeType, &a.SizeBytes, &a.SHA256, &localPath); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	if localPath.Valid {
		if _, err := os.Stat(localPath.String); err == nil {
			a.Downloaded = true
			a.LocalPath = localPath.String
		}
	}
	return &a, nil
}

func (s *Store) MarkAssetDownloaded(assetID, localPath, sha256Hex string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO downloaded_assets (asset_id, local_path, sha256, downloaded_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(asset_id) DO UPDATE SET local_path=excluded.local_path, sha256=excluded.sha256, downloaded_at=excluded.downloaded_at`,
		assetID, localPath, sha256Hex, now); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE assets SET sha256 = ? WHERE asset_id = ? AND (sha256 = '' OR sha256 != ?)`,
		sha256Hex, assetID, sha256Hex); err != nil {
		return err
	}
	return tx.Commit()
}

func scanRecords(rows *sql.Rows) ([]protocol.Record, error) {
	var out []protocol.Record
	for rows.Next() {
		var r protocol.Record
		var created, tz sql.NullString
		if err := rows.Scan(&r.ID, &r.Kind, &r.ArchiveDay, &r.Title, &created, &tz, &r.BodyText, &r.PayloadJSON, &r.ContentHash); err != nil {
			return nil, err
		}
		if created.Valid {
			r.CreatedAt = &created.String
		}
		if tz.Valid {
			r.TimeZone = &tz.String
		}
		out = append(out, r)
	}
	return out, nil
}

func ftsEscape(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	var quoted []string
	for _, f := range fields {
		escaped := strings.ReplaceAll(f, `"`, `""`)
		quoted = append(quoted, fmt.Sprintf(`"%s"`, escaped))
	}
	return strings.Join(quoted, " AND ")
}
