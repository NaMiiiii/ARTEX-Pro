package sandbox

import (
	"context"
	"net"
	"net/netip"
	"testing"
)

func openTestPolicy(t *testing.T, domains, cidrs []string) *EgressPolicy {
	t.Helper()
	p, err := NewEgressPolicy("t-open", domains, cidrs, nil)
	if err != nil {
		t.Fatalf("NewEgressPolicy: %v", err)
	}
	p.DefaultAllow = true
	p.Resolver = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	return p
}

// TestOpenEgressAllowsUnscopedTargets verifies D4: with DefaultAllow and no
// task scope, targets the panel could reach before the sandbox stay reachable,
// including internal/private targets.
func TestOpenEgressAllowsUnscopedTargets(t *testing.T) {
	p := openTestPolicy(t, nil, nil)
	ctx := context.Background()
	for _, target := range []struct {
		host string
		port int
	}{
		{"93.184.216.34", 443},
		{"10.1.2.3", 8080},
		{"172.16.5.4", 22},
		{"192.168.1.10", 80},
		{"example.com", 443},
	} {
		if _, err := p.Check(ctx, target.host, target.port, "https-connect"); err != nil {
			t.Fatalf("open egress denied %s:%d: %v", target.host, target.port, err)
		}
	}
}

// TestOpenEgressBlocksPlatformAndDenyRules verifies D4: platform/special
// ranges and explicit deny rules stay blocked in default-allow mode.
func TestOpenEgressBlocksPlatformAndDenyRules(t *testing.T) {
	p := openTestPolicy(t, nil, nil)
	if err := p.SetDeny([]DenyRule{{Kind: "exact_domain", Pattern: "blocked.example.com"}}); err != nil {
		t.Fatalf("SetDeny: %v", err)
	}
	ctx := context.Background()
	for _, host := range []string{
		"127.0.0.1",           // loopback / panel
		"169.254.169.254",     // cloud metadata
		"169.254.1.1",         // link-local
		"blocked.example.com", // deny rule
	} {
		if _, err := p.Check(ctx, host, 80, "http"); err == nil {
			t.Fatalf("open egress allowed blocked host %s", host)
		}
	}
	// A name resolving to loopback is blocked as well.
	p.Resolver = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if _, err := p.Check(ctx, "localhost.example", 80, "http"); err == nil {
		t.Fatal("open egress allowed a name resolving to loopback")
	}
}

// TestOpenEgressKeepsScopeWhitelist verifies C1: a configured scope still
// restricts egress in default-allow mode.
func TestOpenEgressKeepsScopeWhitelist(t *testing.T) {
	p := openTestPolicy(t, []string{"target.example"}, []string{"10.0.0.0/24"})
	ctx := context.Background()
	if _, err := p.Check(ctx, "10.0.0.5", 80, "http"); err != nil {
		t.Fatalf("in-scope IP denied: %v", err)
	}
	if _, err := p.Check(ctx, "10.0.0.5", 80, "http"); err != nil {
		t.Fatalf("in-scope IP denied: %v", err)
	}
	if _, err := p.Check(ctx, "10.0.1.5", 80, "http"); err == nil {
		t.Fatal("out-of-scope IP allowed despite scope")
	}
	if _, err := p.Check(ctx, "93.184.216.34", 443, "https-connect"); err == nil {
		t.Fatal("out-of-scope public IP allowed despite scope")
	}
	if _, err := p.Check(ctx, "other.example", 80, "http"); err == nil {
		t.Fatal("out-of-scope domain allowed despite scope")
	}
}

// TestDefaultDenyUnchangedWithoutOpenMode verifies the existing fail-closed
// behavior is untouched when DefaultAllow is false.
func TestDefaultDenyUnchangedWithoutOpenMode(t *testing.T) {
	p, err := NewEgressPolicy("t-closed", nil, nil, nil)
	if err != nil {
		t.Fatalf("NewEgressPolicy: %v", err)
	}
	if _, err := p.Check(context.Background(), "93.184.216.34", 443, "https-connect"); err == nil {
		t.Fatal("closed policy allowed a target without scope")
	}
}

// TestOpenEgressCheckURL mirrors the ResolveAndCheck rules for CheckURL.
func TestOpenEgressCheckURL(t *testing.T) {
	p := openTestPolicy(t, nil, nil)
	ctx := context.Background()
	if err := p.CheckURL(ctx, "http://10.0.0.5:8080/"); err != nil {
		t.Fatalf("open CheckURL denied private target: %v", err)
	}
	if err := p.CheckURL(ctx, "http://127.0.0.1/"); err == nil {
		t.Fatal("open CheckURL allowed loopback")
	}
	if err := p.CheckURL(ctx, "http://example.com/"); err != nil {
		t.Fatalf("open CheckURL denied public domain: %v", err)
	}
}

// TestProxyDialFailsClosedForPlatform ensures the open mode never dials a
// blocked platform address.
func TestProxyDialFailsClosedForPlatform(t *testing.T) {
	p := openTestPolicy(t, nil, nil)
	called := false
	p.Dialer = func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, nil
	}
	if _, _, err := p.DialPinned(context.Background(), "169.254.169.254", 80, "http"); err == nil {
		t.Fatal("DialPinned allowed metadata address")
	}
	if called {
		t.Fatal("DialPinned dialed a blocked address")
	}
}
