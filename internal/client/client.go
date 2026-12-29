package client

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Memova-ai/memova-lan-bridge/internal/keystore"
	"github.com/Memova-ai/memova-lan-bridge/internal/protocol"
	"github.com/Memova-ai/memova-lan-bridge/internal/store"
)

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("HTTP %d %s", e.Status, e.Code)
}

type Client struct {
	Host       string
	Port       int
	PinnedFP   string
	Token      string
	Timeout    time.Duration
	capturedFP string
}

func New(host string, port int, pinnedFP, token string) *Client {
	return &Client{
		Host:     host,
		Port:     port,
		PinnedFP: strings.ToLower(pinnedFP),
		Token:    token,
		Timeout:  30 * time.Second,
	}
}

func (c *Client) baseURL() string {
	return fmt.Sprintf("https://%s", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)))
}

func (c *Client) httpClient(captureOnly bool, timeout time.Duration) *http.Client {
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		InsecureSkipVerify: true, // Self-signed LAN cert; validated via SHA-256 pinning below.
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("server presented no TLS certificate")
			}
			sum := sha256.Sum256(rawCerts[0])
			fp := hex.EncodeToString(sum[:])
			if captureOnly {
				c.capturedFP = fp
				if c.PinnedFP != "" && fp != c.PinnedFP {
					return fmt.Errorf("certificate fingerprint mismatch: got %s want %s", fp, c.PinnedFP)
				}
				return nil
			}
			if c.PinnedFP == "" {
				return errors.New("missing pinned certificate fingerprint")
			}
			if fp != c.PinnedFP {
				return fmt.Errorf("certificate fingerprint mismatch: got %s want %s", fp, c.PinnedFP)
			}
			c.capturedFP = fp
			return nil
		},
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   4 * time.Second,
				KeepAlive: 15 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			TLSClientConfig:     tlsCfg,
		},
	}
}

func (c *Client) Health() (protocol.HealthResponse, string, error) {
	var out protocol.HealthResponse
	hc := c.httpClient(c.PinnedFP == "", 10*time.Second)
	resp, err := hc.Get(c.baseURL() + "/v1/health")
	if err != nil {
		return out, "", err
	}
	defer resp.Body.Close()
	if err := decodeOrErr(resp, &out); err != nil {
		return out, "", err
	}
	return out, c.capturedFP, nil
}

func (c *Client) Pair(pairingCode, clientName string) (keystore.Credential, error) {
	// Capture peer TLS certificate fingerprint first via /v1/health.
	health, fp, err := c.Health()
	if err != nil {
		return keystore.Credential{}, fmt.Errorf("failed to reach phone: %w", err)
	}
	if !health.PairingOpen {
		return keystore.Credential{}, errors.New("phone pairing page is not open")
	}
	if !strings.EqualFold(health.CertFP, fp) {
		return keystore.Credential{}, errors.New("server reported cert_fp does not match TLS certificate")
	}
	c.PinnedFP = fp

	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return keystore.Credential{}, err
	}
	nonce := hex.EncodeToString(nonceBytes)
	proof := protocol.ComputeRequestHMAC(pairingCode, fp, nonce, clientName)
	body, err := json.Marshal(protocol.PairingRequest{
		ClientName:  clientName,
		ClientNonce: nonce,
		ProofHMAC:   proof,
	})
	if err != nil {
		return keystore.Credential{}, err
	}

	hc := c.httpClient(false, 15*time.Second)
	resp, err := hc.Post(c.baseURL()+"/v1/pair", "application/json", bytes.NewReader(body))
	if err != nil {
		return keystore.Credential{}, err
	}
	defer resp.Body.Close()

	var pairResp protocol.PairingResponse
	if err := decodeOrErr(resp, &pairResp); err != nil {
		return keystore.Credential{}, err
	}
	expectedServerProof := protocol.ComputeResponseHMAC(pairingCode, fp, nonce, pairResp.ClientID, pairResp.ClientToken)
	if !protocol.EqualHMAC(expectedServerProof, pairResp.ServerProofHMAC) {
		return keystore.Credential{}, errors.New("server pairing proof mismatch (possible MITM)")
	}
	return keystore.Credential{
		DeviceID:    pairResp.DeviceID,
		DeviceName:  pairResp.DeviceName,
		CertFP:      fp,
		ClientID:    pairResp.ClientID,
		ClientToken: pairResp.ClientToken,
		LastHost:    c.Host,
		LastPort:    c.Port,
	}, nil
}

func (c *Client) doAuth(method, path string, body io.Reader, headers map[string]string, timeout time.Duration) (*http.Response, error) {
	req, err := http.NewRequest(method, c.baseURL()+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.httpClient(false, timeout).Do(req)
}

func (c *Client) Status() (protocol.StatusResponse, error) {
	var out protocol.StatusResponse
	resp, err := c.doAuth(http.MethodGet, "/v1/status", nil, nil, 10*time.Second)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	return out, decodeOrErr(resp, &out)
}

func (c *Client) PrepareSnapshot() (protocol.SnapshotPrepareResponse, error) {
	var out protocol.SnapshotPrepareResponse
	resp, err := c.doAuth(http.MethodPost, "/v1/snapshots/prepare", nil, nil, 60*time.Second)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	return out, decodeOrErr(resp, &out)
}

func (c *Client) ReleaseLease(snapshotID, leaseID string) {
	resp, err := c.doAuth(http.MethodDelete, fmt.Sprintf("/v1/snapshots/%s/lease/%s", snapshotID, leaseID), nil, nil, 10*time.Second)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func (c *Client) SyncToStore(s *store.Store, progress func(string)) (store.SyncMeta, error) {
	status, err := c.Status()
	if err != nil {
		return store.SyncMeta{}, err
	}
	if progress != nil {
		progress(fmt.Sprintf("preparing snapshot on %s...", status.DeviceName))
	}
	snap, err := c.PrepareSnapshot()
	if err != nil {
		return store.SyncMeta{}, err
	}
	defer c.ReleaseLease(snap.SnapshotID, snap.LeaseID)

	var records []protocol.Record
	cursor := ""
	for {
		path := fmt.Sprintf("/v1/snapshots/%s/records?limit=100", url.PathEscape(snap.SnapshotID))
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		resp, err := c.doAuth(http.MethodGet, path, nil, nil, 30*time.Second)
		if err != nil {
			return store.SyncMeta{}, err
		}
		var page protocol.RecordsPageResponse
		decErr := decodeOrErr(resp, &page)
		_ = resp.Body.Close()
		if decErr != nil {
			return store.SyncMeta{}, decErr
		}
		records = append(records, page.Records...)
		if progress != nil {
			progress(fmt.Sprintf("fetched %d/%d records", len(records), snap.RecordCount))
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			break
		}
		cursor = *page.NextCursor
	}

	var assets []protocol.Asset
	if snap.Scope == protocol.ScopeAll {
		cursor = ""
		for {
			path := fmt.Sprintf("/v1/snapshots/%s/assets?limit=100", url.PathEscape(snap.SnapshotID))
			if cursor != "" {
				path += "&cursor=" + url.QueryEscape(cursor)
			}
			resp, err := c.doAuth(http.MethodGet, path, nil, nil, 30*time.Second)
			if err != nil {
				return store.SyncMeta{}, err
			}
			var page protocol.AssetsPageResponse
			decErr := decodeOrErr(resp, &page)
			_ = resp.Body.Close()
			if decErr != nil {
				return store.SyncMeta{}, decErr
			}
			assets = append(assets, page.Assets...)
			if page.NextCursor == nil || *page.NextCursor == "" {
				break
			}
			cursor = *page.NextCursor
		}
	}

	meta := store.SyncMeta{
		DeviceID:    status.DeviceID,
		DeviceName:  status.DeviceName,
		Scope:       snap.Scope,
		SnapshotID:  snap.SnapshotID,
		SnapshotAt:  snap.SnapshotAt,
		RecordCount: len(records),
		AssetCount:  len(assets),
	}
	if err := s.CommitSnapshot(meta, records, assets); err != nil {
		return store.SyncMeta{}, err
	}
	return s.Meta()
}

type AssetDownloadResult struct {
	AssetID    string `json:"asset_id"`
	LocalPath  string `json:"local_path"`
	SHA256     string `json:"sha256"`
	SizeBytes  int64  `json:"size_bytes"`
	Resumed    bool   `json:"resumed"`
	CacheHit   bool   `json:"cache_hit"`
	ResumedAt  int64  `json:"resumed_from_bytes,omitempty"`
}

func (c *Client) FetchAsset(s *store.Store, assetID string, progress func(string)) (AssetDownloadResult, error) {
	results, err := c.FetchAssets(s, []string{assetID}, progress)
	if err != nil {
		return AssetDownloadResult{}, err
	}
	return results[0], nil
}

// FetchAssets downloads one or more specifically requested audio assets, reusing
// already-verified local copies offline and creating at most one snapshot lease.
func (c *Client) FetchAssets(s *store.Store, assetIDs []string, progress func(string)) ([]AssetDownloadResult, error) {
	if len(assetIDs) == 0 {
		return nil, errors.New("at least one asset_id is required")
	}

	results := make([]AssetDownloadResult, len(assetIDs))
	type pendingItem struct {
		index int
		asset *store.AssetStatus
	}
	var pending []pendingItem

	for i, assetID := range assetIDs {
		asset, err := s.GetAsset(assetID)
		if err != nil {
			return nil, err
		}
		if asset == nil {
			return nil, fmt.Errorf("asset %s not found in local catalogue (run sync first)", assetID)
		}
		if asset.Downloaded && asset.LocalPath != "" && asset.SHA256 != "" {
			if sha, err := fileSHA256(asset.LocalPath); err == nil && strings.EqualFold(sha, asset.SHA256) {
				results[i] = AssetDownloadResult{
					AssetID:   assetID,
					LocalPath: asset.LocalPath,
					SHA256:    sha,
					SizeBytes: asset.SizeBytes,
					CacheHit:  true,
				}
				continue
			}
		}
		pending = append(pending, pendingItem{index: i, asset: asset})
	}

	if len(pending) == 0 {
		return results, nil
	}

	snap, err := c.PrepareSnapshot()
	if err != nil {
		return nil, err
	}
	defer c.ReleaseLease(snap.SnapshotID, snap.LeaseID)
	if snap.Scope != protocol.ScopeAll {
		return nil, &APIError{Status: 403, Code: "audio_access_denied", Message: "phone is sharing text only"}
	}

	for _, item := range pending {
		res, err := c.downloadAssetFromSnapshot(s, snap.SnapshotID, item.asset, progress)
		if err != nil {
			return nil, err
		}
		results[item.index] = res
	}
	return results, nil
}

func (c *Client) downloadAssetFromSnapshot(s *store.Store, snapshotID string, asset *store.AssetStatus, progress func(string)) (AssetDownloadResult, error) {
	assetID := asset.AssetID
	partPath := filepath.Join(s.StagingDir(), sanitizeFilename(assetID)+".part")
	finalPath := filepath.Join(s.AssetsDir(), sanitizeFilename(asset.Filename))

	var existingSize int64
	if st, err := os.Stat(partPath); err == nil && st.Size() > 0 && st.Size() < asset.SizeBytes {
		existingSize = st.Size()
	} else if err == nil && st.Size() > asset.SizeBytes {
		_ = os.Remove(partPath)
	}

	headers := map[string]string{}
	resumed := false
	if existingSize > 0 {
		headers["Range"] = fmt.Sprintf("bytes=%d-", existingSize)
		resumed = true
		if progress != nil {
			progress(fmt.Sprintf("resuming %s from byte %d/%d", assetID, existingSize, asset.SizeBytes))
		}
	} else if progress != nil {
		progress(fmt.Sprintf("downloading %s (%d bytes)", assetID, asset.SizeBytes))
	}

	path := fmt.Sprintf("/v1/snapshots/%s/assets/%s", url.PathEscape(snapshotID), url.PathEscape(assetID))
	resp, err := c.doAuth(http.MethodGet, path, nil, headers, 0)
	if err != nil {
		return AssetDownloadResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		_ = os.Remove(partPath)
		return AssetDownloadResult{}, errors.New("partial download range invalid; cleared .part file, please retry")
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		var apiErr protocol.ErrorResponse
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		msg := ""
		if apiErr.Message != nil {
			msg = *apiErr.Message
		}
		return AssetDownloadResult{}, &APIError{Status: resp.StatusCode, Code: apiErr.Error, Message: msg}
	}

	flags := os.O_CREATE | os.O_WRONLY
	if resp.StatusCode == http.StatusPartialContent && existingSize > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
		resumed = false
		existingSize = 0
	}

	f, err := os.OpenFile(partPath, flags, 0o600)
	if err != nil {
		return AssetDownloadResult{}, err
	}
	written, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return AssetDownloadResult{}, copyErr
	}
	if closeErr != nil {
		return AssetDownloadResult{}, closeErr
	}

	actualSHA, err := fileSHA256(partPath)
	if err != nil {
		return AssetDownloadResult{}, err
	}
	expectedHeaderSHA := strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Content-SHA256")))
	if len(expectedHeaderSHA) != 64 {
		corruptPath := partPath + ".corrupt"
		_ = os.Rename(partPath, corruptPath)
		return AssetDownloadResult{}, fmt.Errorf("audio_hash_missing: server omitted valid X-Content-SHA256 (quarantined to %s)", corruptPath)
	}
	if !strings.EqualFold(actualSHA, expectedHeaderSHA) || (asset.SHA256 != "" && !strings.EqualFold(actualSHA, asset.SHA256)) {
		corruptPath := partPath + ".corrupt"
		_ = os.Rename(partPath, corruptPath)
		want := expectedHeaderSHA
		if asset.SHA256 != "" {
			want = asset.SHA256
		}
		return AssetDownloadResult{}, fmt.Errorf("audio_hash_mismatch: got %s want %s (quarantined to %s)", actualSHA, want, corruptPath)
	}

	if err := os.Rename(partPath, finalPath); err != nil {
		return AssetDownloadResult{}, err
	}
	if err := s.MarkAssetDownloaded(assetID, finalPath, actualSHA); err != nil {
		return AssetDownloadResult{}, err
	}
	return AssetDownloadResult{
		AssetID:   assetID,
		LocalPath: finalPath,
		SHA256:    actualSHA,
		SizeBytes: existingSize + written,
		Resumed:   resumed,
		ResumedAt: existingSize,
	}, nil
}

func decodeOrErr(resp *http.Response, target any) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return json.NewDecoder(resp.Body).Decode(target)
	}
	var errResp protocol.ErrorResponse
	raw, _ := io.ReadAll(resp.Body)
	if json.Unmarshal(raw, &errResp) == nil && errResp.Error != "" {
		msg := ""
		if errResp.Message != nil {
			msg = *errResp.Message
		}
		return &APIError{Status: resp.StatusCode, Code: errResp.Error, Message: msg}
	}
	return &APIError{Status: resp.StatusCode, Code: "http_error", Message: strings.TrimSpace(string(raw))}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", "..", "_")
	return replacer.Replace(name)
}
