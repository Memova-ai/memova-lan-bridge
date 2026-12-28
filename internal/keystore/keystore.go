package keystore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const servicePrefix = "ai.memova.lan-bridge"

var ErrNotFound = errors.New("pairing credential not found")

type Credential struct {
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	CertFP      string `json:"cert_fp"`
	ClientID    string `json:"client_id"`
	ClientToken string `json:"client_token"`
	LastHost    string `json:"last_host,omitempty"`
	LastPort    int    `json:"last_port,omitempty"`
}

func Save(profile string, cred Credential) error {
	raw, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	if file := os.Getenv("MEMOVA_LAN_KEYRING_FILE"); file != "" {
		return saveFile(file, profile, cred)
	}
	if runtime.GOOS == "darwin" {
		service := serviceName(profile)
		cmd := exec.Command("security", "add-generic-password", "-U", "-s", service, "-a", profile, "-w", string(raw))
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("keychain save failed: %w (%s)", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return fmt.Errorf("OS keyring backend not configured on %s; set MEMOVA_LAN_KEYRING_FILE for local testing", runtime.GOOS)
}

func Load(profile string) (Credential, error) {
	if file := os.Getenv("MEMOVA_LAN_KEYRING_FILE"); file != "" {
		return loadFile(file, profile)
	}
	if runtime.GOOS == "darwin" {
		service := serviceName(profile)
		cmd := exec.Command("security", "find-generic-password", "-s", service, "-a", profile, "-w")
		out, err := cmd.Output()
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == 44 {
				return Credential{}, ErrNotFound
			}
			return Credential{}, ErrNotFound
		}
		var cred Credential
		if err := json.Unmarshal([]byte(strings.TrimSpace(string(out))), &cred); err != nil {
			return Credential{}, fmt.Errorf("corrupt keychain entry: %w", err)
		}
		return cred, nil
	}
	return Credential{}, ErrNotFound
}

func Delete(profile string) error {
	if file := os.Getenv("MEMOVA_LAN_KEYRING_FILE"); file != "" {
		return deleteFile(file, profile)
	}
	if runtime.GOOS == "darwin" {
		service := serviceName(profile)
		_ = exec.Command("security", "delete-generic-password", "-s", service, "-a", profile).Run()
		return nil
	}
	return nil
}

func serviceName(profile string) string {
	return servicePrefix + "." + profile
}

func loadFileMap(path string) (map[string]Credential, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]Credential{}, nil
		}
		return nil, err
	}
	var m map[string]Credential
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]Credential{}
	}
	return m, nil
}

func saveFile(path, profile string, cred Credential) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	m, err := loadFileMap(path)
	if err != nil {
		return err
	}
	m[profile] = cred
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func loadFile(path, profile string) (Credential, error) {
	m, err := loadFileMap(path)
	if err != nil {
		return Credential{}, err
	}
	c, ok := m[profile]
	if !ok {
		return Credential{}, ErrNotFound
	}
	return c, nil
}

func deleteFile(path, profile string) error {
	m, err := loadFileMap(path)
	if err != nil {
		return err
	}
	delete(m, profile)
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
