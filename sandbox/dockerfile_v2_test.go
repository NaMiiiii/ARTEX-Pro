package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestWorkerDockerfileMatchesV2Spec pins the D3 worker image contract: the
// worker is the panel image plus tmux/ca-certificates and the exec entrypoint,
// runs as root inside the container, and mounts task data/skills at runtime
// instead of baking them into the image.
func TestWorkerDockerfileMatchesV2Spec(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "Dockerfile.worker"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	for _, want := range []string{
		"ARG BASE_IMAGE=",
		"FROM ${BASE_IMAGE}",
		"USER root",
		"apt-get install -y --no-install-recommends tmux ca-certificates",
		"COPY --from=wrap-build /out/artex-exec-wrap /usr/local/bin/artex-exec-wrap",
		`CMD ["/usr/local/bin/artex-exec-wrap", "--init"]`,
		"ENV HOME=/root",
		"PYTHONPYCACHEPREFIX=/usr/local/lib/artex-pycache",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("Dockerfile.worker missing %q", want)
		}
	}
	var body []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		body = append(body, line)
	}
	code := strings.Join(body, "\n")
	for _, forbidden := range []string{"docker.sock", "/app/keys", "COPY skills/", "Dockerfile.mcp-rea"} {
		if strings.Contains(code, forbidden) {
			t.Errorf("Dockerfile.worker must not contain %q", forbidden)
		}
	}
}

// TestSandboxImageDockerfilesPinBaseDigests keeps the runner and egress-proxy
// build images pinned by digest so a rebuild runs the reviewed base.
func TestSandboxImageDockerfilesPinBaseDigests(t *testing.T) {
	digest := regexp.MustCompile(`^[^@\s]+:[^@\s]+@sha256:[0-9a-f]{64}$`)
	for _, name := range []string{"Dockerfile.runner", "Dockerfile.egress-proxy"} {
		raw, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		stages := map[string]bool{}
		froms := 0
		for i, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 0 || !strings.EqualFold(fields[0], "FROM") {
				continue
			}
			froms++
			args := fields[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "--") {
				args = args[1:]
			}
			if len(args) == 0 {
				t.Errorf("%s:%d: FROM without an image", name, i+1)
				continue
			}
			image := args[0]
			if !stages[strings.ToLower(image)] && image != "scratch" && !digest.MatchString(image) {
				t.Errorf("%s:%d: FROM %s is not pinned as tag@sha256:<digest>", name, i+1, image)
			}
			if len(args) >= 3 && strings.EqualFold(args[1], "AS") {
				stages[strings.ToLower(args[2])] = true
			}
		}
		if froms == 0 {
			t.Errorf("%s: no FROM line", name)
		}
	}
}
