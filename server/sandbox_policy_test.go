package server

import (
	"strings"
	"testing"

	"github.com/wpsec/ARTEX-local/sandbox"
)

func TestCapSandboxScopeDedupesAndBounds(t *testing.T) {
	in := []string{"", " a.com ", "a.com", "b.com", "10.0.0.0/24", "10.0.0.0/24"}
	out := capSandboxScope(in)
	if len(out) != 3 {
		t.Fatalf("want 3 unique entries, got %v", out)
	}
	if out[0] != "a.com" || out[1] != "b.com" || out[2] != "10.0.0.0/24" {
		t.Fatalf("unexpected entries: %v", out)
	}
	// Oversized input is bounded to MaxScopeEntries.
	many := make([]string, 0, sandbox.MaxScopeEntries+10)
	for i := 0; i < sandbox.MaxScopeEntries+10; i++ {
		many = append(many, "d"+string(rune('a'+i%26))+".example.com"+string(rune('0'+i%10))+strings.Repeat("x", 4))
	}
	if got := len(capSandboxScope(many)); got > sandbox.MaxScopeEntries {
		t.Fatalf("scope not bounded: %d", got)
	}
}

func TestValidSandboxDenyRule(t *testing.T) {
	ok := []sandbox.DenyRule{
		{Kind: "exact_domain", Pattern: "blocked.example.com"},
		{Kind: "fuzzy_domain", Pattern: "gov.cn"},
		{Kind: "exact_ip", Pattern: "203.0.113.5"},
		{Kind: "cidr", Pattern: "198.51.100.0/24"},
	}
	for _, r := range ok {
		if !validSandboxDenyRule(r) {
			t.Fatalf("valid rule rejected: %+v", r)
		}
	}
	bad := []sandbox.DenyRule{
		{Kind: "exact_url", Pattern: "http://example.com/a"},
		{Kind: "exact_ip", Pattern: "not-an-ip"},
		{Kind: "", Pattern: "x"},
	}
	for _, r := range bad {
		if validSandboxDenyRule(r) {
			t.Fatalf("invalid rule accepted: %+v", r)
		}
	}
}

func TestSandboxCaptureTokenStableAndValid(t *testing.T) {
	tok := sandboxCaptureToken()
	if tok != sandboxCaptureToken() {
		t.Fatal("capture token is not stable within a process")
	}
	if tok == "" || len(tok) > sandbox.MaxCaptureTokenBytes {
		t.Fatalf("capture token length invalid: %q", tok)
	}
	for _, r := range tok {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			t.Fatalf("capture token has invalid character %q", r)
		}
	}
}

func TestApplySandboxNetPolicyNilSafe(t *testing.T) {
	var nilSrv *Server
	req := sandbox.ExecRequest{Argv: []string{"echo"}}
	if err := nilSrv.applySandboxNetPolicy(t.Context(), "1", &req); err != nil {
		t.Fatalf("nil server returned error: %v", err)
	}
	if req.Capture != nil || len(req.DenyRules) != 0 || len(req.ScopeDomains) != 0 {
		t.Fatalf("nil server mutated request: %+v", req)
	}
	// A Server with no manager keeps the request untouched.
	s := &Server{}
	if err := s.applySandboxNetPolicy(t.Context(), "1", &req); err != nil {
		t.Fatalf("manager-less server returned error: %v", err)
	}
	if req.Capture != nil || len(req.DenyRules) != 0 {
		t.Fatalf("manager-less server mutated request: %+v", req)
	}
}

func TestReconcileSandboxOrphansSkipsWithoutClient(t *testing.T) {
	// Must be a no-op (and not panic) when the sandbox is disabled.
	s := &Server{}
	s.reconcileSandboxOrphans()
}
