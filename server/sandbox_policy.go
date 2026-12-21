package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/wpsec/ARTEX-local/db"
	"github.com/wpsec/ARTEX-local/sandbox"
)

// Task sandbox egress policy and traffic capture wiring (C1, D4, M5).
//
// Every sandbox exec carries the task's egress policy to the runner:
//   - scope: for a red-team task (cyberspace selection + confirmed
//     authorization) the same scope whitelist the panel-side task proxy
//     enforces; other tasks keep the panel's original open egress (D4).
//   - deny rules: the enabled global asset intercept rules plus the task's
//     block rules, mapped onto the egress proxy's rule kinds.
//   - capture: while traffic capture is on, the recording proxy's CA (PEM,
//     certificates only) and a stable per-process capture token, so the task's
//     egress proxy chains its allowed traffic to the recording proxy and the
//     worker trusts the recording CA.
//
// A red-team task without a confirmed authorization scope fails closed with a
// tool error, the same outcome the panel-side task proxy produces.

// sandboxCaptureToken returns a stable per-panel-process capture token of
// [A-Za-z0-9_-] characters. The runner includes it in the task proxy
// fingerprint, so a stable value avoids recreating a chained proxy per exec.
func sandboxCaptureToken() string {
	sandboxCaptureTokenOnce.Do(func() {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			// Fallback still satisfies the token format; the recording proxy
			// remains the authority on capture.
			sandboxCaptureTokenVal = "artex-sandbox-capture"
			return
		}
		sandboxCaptureTokenVal = hex.EncodeToString(b)
	})
	return sandboxCaptureTokenVal
}

var (
	sandboxCaptureTokenOnce sync.Once
	sandboxCaptureTokenVal  string
)

// sandboxCapture returns the capture state for one exec while traffic capture
// is on, or nil when capture is off or the CA is unavailable.
func (s *Server) sandboxCapture() *sandbox.ExecCapture {
	if s == nil || s.m == nil || !s.m.TrafficEnabled() {
		return nil
	}
	caPath := s.m.ProxyCACert()
	if caPath == "" {
		return nil
	}
	pem, err := os.ReadFile(caPath)
	if err != nil || len(pem) == 0 || len(pem) > sandbox.MaxCaptureCAPEMBytes {
		log.Printf("[sandbox] traffic capture CA unavailable (%s): err=%v size=%d", caPath, err, len(pem))
		return nil
	}
	return &sandbox.ExecCapture{CACertPEM: string(pem), Token: sandboxCaptureToken()}
}

// applySandboxNetPolicy fills the scope, deny rules and capture state of one
// sandbox exec request. An error means the task's network policy cannot be
// built (e.g. a red-team task without a confirmed authorization scope); the
// caller surfaces it as an ordinary tool error and does not change task state.
func (s *Server) applySandboxNetPolicy(ctx context.Context, taskID string, req *sandbox.ExecRequest) error {
	if s == nil || s.m == nil || req == nil {
		return nil
	}
	req.Capture = s.sandboxCapture()
	numID, err := strconv.ParseInt(strings.TrimSpace(taskID), 10, 64)
	if err != nil || numID <= 0 {
		return nil
	}
	assets := s.m.Assets()
	if assets == nil {
		return nil
	}
	selected, err := assets.HasTaskCyberspaceSearchSelection(ctx, numID)
	if err != nil {
		return fmt.Errorf("check red-team task selection: %w", err)
	}
	if selected {
		authorized, err := assets.HasTaskCyberspaceAuthorization(ctx, numID)
		if err != nil {
			return fmt.Errorf("check confirmed task authorization: %w", err)
		}
		if !authorized {
			return errors.New("red-team task has no confirmed authorization scope")
		}
		domains, cidrs, err := assets.TaskCyberspaceAuthorizationScopes(numID)
		if err != nil {
			return fmt.Errorf("load task authorization scope: %w", err)
		}
		scopeRows, err := assets.ListTaskScope(numID)
		if err != nil {
			return fmt.Errorf("load task scope: %w", err)
		}
		for _, row := range scopeRows {
			if row.Source == "cyberspace" && (row.Kind == "ip" || row.Kind == "cidr") {
				if net := strings.TrimSpace(row.Net); net != "" {
					cidrs = append(cidrs, net)
				}
			}
		}
		req.ScopeDomains = capSandboxScope(domains)
		req.ScopeCIDRs = capSandboxScope(cidrs)
		if len(req.ScopeDomains) == 0 && len(req.ScopeCIDRs) == 0 {
			// Fail closed: an empty scope would open egress to everything.
			return errors.New("red-team task authorization scope is empty")
		}
	}
	req.DenyRules = sandboxDenyRules(assets, numID)
	return nil
}

// capSandboxScope bounds a scope list to what ValidateExecRequest accepts
// (entry count and the comma-joined environment size).
func capSandboxScope(entries []string) []string {
	const maxBytes = sandbox.MaxScopeBytes - 1024
	out := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	used := 0
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" || seen[e] {
			continue
		}
		if len(out) >= sandbox.MaxScopeEntries || used+len(e)+1 > maxBytes {
			break
		}
		seen[e] = true
		out = append(out, e)
		used += len(e) + 1
	}
	return out
}

// sandboxDenyRules maps the enabled asset/task intercept block rules onto the
// egress proxy's deny rule kinds. Rule kinds the egress proxy cannot express
// (URL rules, fuzzy IP) are skipped: the egress proxy only sees host and
// address.
func sandboxDenyRules(assets *db.AssetStore, taskID int64) []sandbox.DenyRule {
	if assets == nil {
		return nil
	}
	var rules []db.AssetInterceptRule
	if global, err := assets.ListAssetInterceptRules(); err == nil {
		rules = append(rules, global...)
	} else {
		log.Printf("[sandbox] task %d: load asset intercept rules failed: %v", taskID, err)
	}
	if taskBlock, _, err := assets.TaskInterceptRulesSplit(taskID); err == nil {
		rules = append(rules, taskBlock...)
	} else {
		log.Printf("[sandbox] task %d: load task intercept rules failed: %v", taskID, err)
	}
	const maxBytes = sandbox.MaxDenyEnvBytes - 4096
	out := make([]sandbox.DenyRule, 0, len(rules))
	seen := make(map[string]bool, len(rules))
	used := 0
	for _, r := range rules {
		if !r.Enabled || r.Action == "allow" {
			continue
		}
		var kind string
		switch r.Kind {
		case "exact_domain", "fuzzy_domain", "exact_ip", "cidr":
			kind = r.Kind
		default:
			continue
		}
		pattern := strings.TrimSpace(r.Pattern)
		key := kind + "\x00" + pattern
		if pattern == "" || seen[key] {
			continue
		}
		rule := sandbox.DenyRule{Kind: kind, Pattern: pattern}
		if !validSandboxDenyRule(rule) {
			continue
		}
		if len(out) >= sandbox.MaxDenyRules || used+len(pattern)+len(kind)+32 > maxBytes {
			break
		}
		seen[key] = true
		out = append(out, rule)
		used += len(pattern) + len(kind) + 32
	}
	return out
}

// validSandboxDenyRule reports whether the runner's policy parser accepts the
// rule, so one odd configured rule never fails every sandbox exec.
func validSandboxDenyRule(r sandbox.DenyRule) bool {
	p, err := sandbox.NewEgressPolicy("", nil, nil, nil)
	if err != nil {
		return false
	}
	return p.SetDeny([]sandbox.DenyRule{r}) == nil
}
