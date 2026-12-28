package protocol

import "testing"

func TestNormalizeAndHMAC(t *testing.T) {
	norm := NormalizePairingCode("abcd-efgh ijkl-2345")
	if norm != "ABCDEFGHIJKL2345" {
		t.Fatalf("unexpected normalized code: %q", norm)
	}
	mac1 := ComputeRequestHMAC("abcd-efgh-ijkl-2345", "AABB", "n1", "Mac")
	mac2 := ComputeRequestHMAC("ABCDEFGHIJKL2345", "aabb", "n1", "Mac")
	if !EqualHMAC(mac1, mac2) {
		t.Fatalf("expected equal HMACs: %s vs %s", mac1, mac2)
	}
	resp1 := ComputeResponseHMAC("abcd-efgh-ijkl-2345", "aabb", "n1", "c1", "tok1")
	resp2 := ComputeResponseHMAC("abcd-efgh-ijkl-2345", "aabb", "n1", "c1", "tok2")
	if EqualHMAC(resp1, resp2) {
		t.Fatal("expected different HMACs for different tokens")
	}
}
