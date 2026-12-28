package protocol

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

const (
	Version     = 1
	ServiceType = "_memova-lan._tcp"
	ScopeText   = "text"
	ScopeAll    = "text_audio"
)

type Record struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	ArchiveDay  string  `json:"archive_day"`
	Title       string  `json:"title"`
	CreatedAt   *string `json:"created_at"`
	TimeZone    *string `json:"time_zone"`
	BodyText    string  `json:"body_text"`
	PayloadJSON string  `json:"payload_json"`
	ContentHash string  `json:"content_hash"`
}

type Asset struct {
	AssetID       string `json:"asset_id"`
	RecordingID   string `json:"recording_id"`
	RecordingKind string `json:"recording_kind"`
	ArchiveDay    string `json:"archive_day"`
	PartIndex     int    `json:"part_index"`
	PartCount     int    `json:"part_count"`
	Filename      string `json:"filename"`
	MimeType      string `json:"mime_type"`
	SizeBytes     int64  `json:"size_bytes"`
	SHA256        string `json:"sha256"`
}

type HealthResponse struct {
	ProtocolVersion int    `json:"protocol_version"`
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	PairingOpen     bool   `json:"pairing_open"`
	Scope           string `json:"scope"`
	CertFP          string `json:"cert_fp"`
}

type PairingRequest struct {
	ClientName  string `json:"client_name"`
	ClientNonce string `json:"client_nonce"`
	ProofHMAC   string `json:"proof_hmac"`
}

type PairingResponse struct {
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	ClientID        string `json:"client_id"`
	ClientToken     string `json:"client_token"`
	CertFP          string `json:"cert_fp"`
	ServerProofHMAC string `json:"server_proof_hmac"`
}

type StatusResponse struct {
	ProtocolVersion int     `json:"protocol_version"`
	DeviceID        string  `json:"device_id"`
	DeviceName      string  `json:"device_name"`
	Scope           string  `json:"scope"`
	SnapshotID      *string `json:"snapshot_id"`
	SnapshotAt      *string `json:"snapshot_at"`
	RecordCount     *int    `json:"record_count"`
	AssetCount      *int    `json:"asset_count"`
}

type SnapshotPrepareResponse struct {
	SnapshotID  string `json:"snapshot_id"`
	LeaseID     string `json:"lease_id"`
	SnapshotAt  string `json:"snapshot_at"`
	Scope       string `json:"scope"`
	RecordCount int    `json:"record_count"`
	AssetCount  int    `json:"asset_count"`
}

type RecordsPageResponse struct {
	SnapshotID string   `json:"snapshot_id"`
	SnapshotAt string   `json:"snapshot_at"`
	Scope      string   `json:"scope"`
	Records    []Record `json:"records"`
	NextCursor *string  `json:"next_cursor"`
}

type AssetsPageResponse struct {
	SnapshotID string  `json:"snapshot_id"`
	Assets     []Asset `json:"assets"`
	NextCursor *string `json:"next_cursor"`
}

type ErrorResponse struct {
	Error   string  `json:"error"`
	Message *string `json:"message"`
}

func NormalizePairingCode(input string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(input) {
		if r == '-' || unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func ComputeRequestHMAC(code, certFP, clientNonce, clientName string) string {
	mac := hmac.New(sha256.New, []byte(NormalizePairingCode(code)))
	msg := "memova-lan-v1:pair-req:" + strings.ToLower(certFP) + ":" + clientNonce + ":" + clientName
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func ComputeResponseHMAC(code, certFP, clientNonce, clientID, clientToken string) string {
	mac := hmac.New(sha256.New, []byte(NormalizePairingCode(code)))
	msg := "memova-lan-v1:pair-resp:" + strings.ToLower(certFP) + ":" + clientNonce + ":" + clientID + ":" + clientToken
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func EqualHMAC(a, b string) bool {
	return hmac.Equal([]byte(strings.ToLower(a)), []byte(strings.ToLower(b)))
}

func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
