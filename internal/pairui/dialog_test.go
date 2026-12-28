package pairui

import (
	"strings"
	"testing"
)

func TestSanitizeDeviceName(t *testing.T) {
	got := sanitizeDeviceName("Fred\"s \\iPhone\n123")
	if strings.ContainsAny(got, "\"\\\n") {
		t.Fatalf("unexpected unsafe chars in %q", got)
	}
	if got != "Freds iPhone123" {
		t.Fatalf("unexpected sanitized name: %q", got)
	}
	if sanitizeDeviceName("   ") != "iPhone" {
		t.Fatal("expected empty name fallback to iPhone")
	}
	long := strings.Repeat("a", 80)
	if len([]rune(sanitizeDeviceName(long))) != 48 {
		t.Fatalf("expected length cap 48, got %d", len([]rune(sanitizeDeviceName(long))))
	}
}

func TestPromptPairingCodeUsesTestEnv(t *testing.T) {
	t.Setenv("MEMOVA_LAN_TEST_PAIRING_CODE", "  ABCD-EFGH-IJKL-2345  ")
	code, err := PromptPairingCode("iPhone")
	if err != nil {
		t.Fatal(err)
	}
	if code != "ABCD-EFGH-IJKL-2345" {
		t.Fatalf("unexpected code: %q", code)
	}
}
