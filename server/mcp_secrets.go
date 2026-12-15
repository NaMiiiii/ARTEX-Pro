package server

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
)

const mcpSecretPrefix = "ARTEX_MCP_SECRET_"

var mcpSecretReference = regexp.MustCompile(`\$\{(ARTEX_MCP_SECRET_[A-Z0-9_]+)\}`)

// mcpFreshSecrets holds runtime-issued secrets: values minted at each MCP
// connection (e.g. a freshly signed UI JWT) instead of static process-env
// values. Registration happens once at server construction, before any MCP
// connection; lookups are read-only afterwards.
var (
	mcpFreshSecretsMu sync.RWMutex
	mcpFreshSecrets   = map[string]func() (string, bool){}
)

// registerMCPFreshSecret registers a per-connection issuer for
// ${ARTEX_MCP_SECRET_<NAME>} references. Issued values take precedence over
// the process environment.
func registerMCPFreshSecret(name string, issue func() (string, bool)) {
	mcpFreshSecretsMu.Lock()
	defer mcpFreshSecretsMu.Unlock()
	mcpFreshSecrets[mcpSecretPrefix+name] = issue
}

func lookupFreshSecret(name string) (string, bool) {
	mcpFreshSecretsMu.RLock()
	issue, ok := mcpFreshSecrets[name]
	mcpFreshSecretsMu.RUnlock()
	if !ok {
		return "", false
	}
	v, issued := issue()
	if !issued || v == "" {
		return "", false
	}
	return v, true
}

func resolveMCPEnv(raw json.RawMessage) (map[string]string, error) {
	return resolveMCPEnvWithLookup(jsonStrMap(raw), os.LookupEnv)
}

func resolveMCPEnvWithLookup(env map[string]string, lookup func(string) (string, bool)) (map[string]string, error) {
	baseLookup := lookup
	lookup = func(name string) (string, bool) {
		if v, ok := lookupFreshSecret(name); ok {
			return v, true
		}
		return baseLookup(name)
	}
	resolved := make(map[string]string, len(env))
	for key, value := range env {
		if !strings.Contains(value, "${"+mcpSecretPrefix) {
			resolved[key] = value
			continue
		}

		matches := mcpSecretReference.FindAllStringSubmatch(value, -1)
		if len(matches) == 0 {
			return nil, fmt.Errorf("MCP 环境变量引用格式无效")
		}
		for _, match := range matches {
			name := match[1]
			secret, ok := lookup(name)
			if !ok || secret == "" {
				return nil, fmt.Errorf("MCP 环境变量未设置: %s", name)
			}
			value = strings.ReplaceAll(value, "${"+name+"}", secret)
		}
		if strings.Contains(value, "${"+mcpSecretPrefix) {
			return nil, fmt.Errorf("MCP 环境变量引用格式无效")
		}
		resolved[key] = value
	}
	return resolved, nil
}
