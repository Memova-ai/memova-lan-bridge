package pairui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"unicode"
)

var ErrCancelled = errors.New("pairing cancelled by user")

func PromptPairingCode(deviceName string) (string, error) {
	// Isolated automated test hook (never exposed as a CLI flag or MCP parameter).
	if testCode := strings.TrimSpace(os.Getenv("MEMOVA_LAN_TEST_PAIRING_CODE")); testCode != "" {
		return testCode, nil
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("native pairing dialog is currently supported on macOS only; run `memova-lan pair` in a local terminal")
	}

	script := buildDialogScript(deviceName)

	cmd := exec.Command("/usr/bin/osascript", "-e", script)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := stderr.String()
		if strings.Contains(errText, "-128") || strings.Contains(strings.ToLower(errText), "cancel") {
			return "", ErrCancelled
		}
		return "", fmt.Errorf("failed to open pairing dialog: %w (%s)", err, strings.TrimSpace(errText))
	}

	code := strings.TrimSpace(stdout.String())
	if code == "" {
		return "", errors.New("empty pairing code")
	}
	return code, nil
}

func buildDialogScript(deviceName string) string {
	safeName := sanitizeDeviceName(deviceName)
	prompt := fmt.Sprintf("请输入 %s 上显示的 8 位配对码（无需输入空格或横杠，不区分大小写；仅本机校验，不会发送到聊天记录）：", safeName)
	return fmt.Sprintf(`display dialog %q default answer "" with title "Memova 局域网配对" buttons {"取消", "配对"} default button "配对" cancel button "取消"
return text returned of result`, prompt)
}

func sanitizeDeviceName(name string) string {
	var b strings.Builder
	count := 0
	for _, r := range name {
		if r == '"' || r == '\\' || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 48 {
			break
		}
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" {
		return "iPhone"
	}
	return clean
}
