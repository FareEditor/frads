package deploy

import (
	"strings"
	"testing"

	"github.com/chiezkeik/frads/internal/config"
)

func TestParamsNormalizeAndValidate(t *testing.T) {
	cfg := config.DefaultConfig()
	p := Params{
		IP:          "136.148.220.254",
		Domain:      "SE.Eugene-Fare.Site",
		CountryCode: "se",
	}
	p.Normalize(&cfg)
	if err := p.Validate(); err != nil {
		t.Fatalf("expected valid params, got %v", err)
	}
	if p.Domain != "se.eugene-fare.site" {
		t.Fatalf("expected lowercased domain, got %q", p.Domain)
	}
	if p.CountryCode != "SE" {
		t.Fatalf("expected uppercased country code, got %q", p.CountryCode)
	}
	if p.NodePort != 6767 {
		t.Fatalf("expected default port 6767, got %d", p.NodePort)
	}
	if p.RealityPath != "/api/v2/feed" {
		t.Fatalf("expected default path /api/v2/feed, got %q", p.RealityPath)
	}
	if !strings.HasPrefix(p.InboundTag, "VLESS_XHTTP_REALITY_") {
		t.Fatalf("unexpected inbound tag: %q", p.InboundTag)
	}
}

func TestParamsValidationRejectsBadInput(t *testing.T) {
	cfg := config.DefaultConfig()
	bad := Params{IP: "not-an-ip", Domain: "bad", NodePort: 80}
	bad.Normalize(&cfg)
	if err := bad.Validate(); err == nil {
		t.Fatal("expected validation failure")
	}
}

func TestMergeAuthorizedKeysDeduplicates(t *testing.T) {
	merged := mergeAuthorizedKeys("ssh-ed25519 AAAA1 user1\n\n", []string{
		"ssh-ed25519 AAAA1 user1",
		"ssh-ed25519 AAAA2 user2",
	})
	lines := strings.Split(strings.TrimSpace(merged), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 unique keys, got %d: %v", len(lines), lines)
	}
}
