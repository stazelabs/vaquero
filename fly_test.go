package vaquero_test

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The container image (VAQ-296): a base pinned by digest, the release binary
// only, run as root on purpose (a fly volume mounts root-owned), serving by default.
func TestDockerfile(t *testing.T) {
	d := read(t, "Dockerfile")
	if !regexp.MustCompile(`(?m)^FROM gcr\.io/distroless/static-debian12@sha256:[0-9a-f]{64}$`).MatchString(d) {
		t.Error("the base must be distroless static-debian12 pinned by sha256 digest")
	}
	for _, want := range []string{
		"COPY --chmod=0755 ${TARGETPLATFORM}/vaquero /vaquero",
		"USER 0\n",
		`ENTRYPOINT ["/vaquero"]`,
		`CMD ["serve"]`,
	} {
		if !strings.Contains(d, want) {
			t.Errorf("Dockerfile lacks %q", want)
		}
	}
	if strings.Count(d, "FROM ") != 1 || strings.Contains(d, "nonroot") {
		t.Error("one stage, and the image no longer claims nonroot")
	}
}

// The release workflow publishes the image after the formula, to ghcr.io,
// for both platforms, with only the permission it needs.
func TestReleaseWorkflowPublishesTheImage(t *testing.T) {
	w := read(t, ".github/workflows/release.yml")
	for _, want := range []string{
		"packages: write",
		"ghcr.io/stazelabs/vaquero:$v",
		"ghcr.io/stazelabs/vaquero:latest",
		"--platform linux/amd64,linux/arm64",
		"registry: ghcr.io",
		"docker/login-action@",
		"docker/setup-buildx-action@",
	} {
		if !strings.Contains(w, want) {
			t.Errorf("release.yml lacks %q", want)
		}
	}
	formula, image := strings.Index(w, "Publish the Homebrew formula"), strings.Index(w, "Build and push the image")
	if formula < 0 || image < formula {
		t.Error("the image is built after the formula step, so its failure never blocks the formula")
	}
	if strings.Contains(w, "dockers:") || strings.Contains(read(t, ".goreleaser.yaml"), "dockers") {
		t.Error("the image is built by the workflow from the archives, not by goreleaser")
	}
}

// fly.toml holds settings only: the design's environment, one volume at
// /data, the health check, and nothing that looks like a secret.
func TestFlyToml(t *testing.T) {
	f := read(t, "deploy/fly/fly.toml")
	env := map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^\s+(VQ_[A-Z0-9_]+) = "([^"]*)"`).FindAllStringSubmatch(f, -1) {
		env[m[1]] = m[2]
	}
	want := map[string]string{
		"VQ_MODE":             "hosted",
		"VQ_ADDR":             "0.0.0.0:8080",
		"VQ_DATA_DIR":         "/data",
		"VQ_PUBLIC_URL":       "https://your-app-name.fly.dev",
		"VQ_CLIENT_IP_HEADER": "Fly-Client-IP",
	}
	if len(env) != len(want) {
		t.Errorf("env %v, want exactly %v", env, want)
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s = %q, want %q", k, env[k], v)
		}
	}
	for _, line := range []string{
		`destination = "/data"`, `internal_port = 8080`, `force_https = true`,
		`auto_stop_machines = "stop"`, `min_machines_running = 0`, `kill_timeout = 40`, `path = "/healthz"`,
	} {
		if !strings.Contains(f, line) {
			t.Errorf("fly.toml lacks %q", line)
		}
	}
	for _, bad := range []string{"PASSWORD", "SECRET", "TOKEN", "ACCESS_KEY", "VQ_S3_", "[processes"} {
		for l := range strings.SplitSeq(f, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(l), "#") && strings.Contains(strings.ToUpper(l), bad) {
				t.Errorf("fly.toml holds %q: secrets go in fly secrets (%s)", bad, l)
			}
		}
	}
	if n := strings.Count(f, "[[mounts]]"); n != 1 {
		t.Errorf("%d mounts, want one volume", n)
	}
}
