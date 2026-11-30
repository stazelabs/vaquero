package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLocalDefaults(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"HOME": "/home/u"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeLocal || c.Addr != "127.0.0.1:7878" || c.LogFormat != "text" || c.LogLevel != "info" {
		t.Fatalf("%+v", c)
	}
	if c.DBPath != filepath.Join(c.DataDir, "vaquero.db") {
		t.Fatalf("%q", c.DBPath)
	}
}

func TestDefaultDataDir(t *testing.T) {
	for _, tc := range []struct {
		goos string
		env  map[string]string
		want string
	}{
		{"darwin", map[string]string{"HOME": "/Users/u"}, "/Users/u/Library/Application Support/vaquero"},
		{"linux", map[string]string{"HOME": "/home/u"}, "/home/u/.local/share/vaquero"},
		{"linux", map[string]string{"HOME": "/home/u", "XDG_DATA_HOME": "/x"}, "/x/vaquero"},
	} {
		got, err := DefaultDataDir(tc.goos, env(tc.env))
		if err != nil || got != tc.want {
			t.Fatalf("%s: %q %v", tc.goos, got, err)
		}
	}
	if _, err := DefaultDataDir("linux", env(nil)); err == nil {
		t.Fatal("want error with no HOME")
	}
}

func TestDataDirOverride(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/tmp/vq"}))
	if err != nil || c.DBPath != "/tmp/vq/vaquero.db" {
		t.Fatalf("%q %v", c.DBPath, err)
	}
}

// Review Focus 1
func TestLocalRefusesNonLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:7878", ":7878", "192.168.1.5:7878", "example.com:7878"} {
		_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": addr}))
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Fatalf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:9000", "localhost:9000", "[::1]:9000"} {
		if _, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": addr})); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}

func TestHostedNeedsPublicURL(t *testing.T) {
	_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_MODE": "hosted"}))
	if err == nil || !strings.Contains(err.Error(), "VQ_PUBLIC_URL") {
		t.Fatalf("%v", err)
	}
}

func hostedEnv(extra map[string]string) func(string) string {
	m := map[string]string{"HOME": "/h", "VQ_MODE": "hosted"}
	maps.Copy(m, extra)
	return env(m)
}

func TestHostedPublicURL(t *testing.T) {
	for raw, host := range map[string]string{
		"https://vq.example.com":  "vq.example.com",
		"https://vq.example.com/": "vq.example.com",
		"https://VQ.Example.com":  "vq.example.com",
		"http://127.0.0.1:7999":   "127.0.0.1",
	} {
		c, err := FromEnv(hostedEnv(map[string]string{"VQ_PUBLIC_URL": raw}))
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		if c.PublicHost() != host || c.PublicHTTPS() != strings.HasPrefix(raw, "https") {
			t.Errorf("%s: host %q https %v", raw, c.PublicHost(), c.PublicHTTPS())
		}
	}
	const want = "VQ_PUBLIC_URL must be an https:// address (http:// only for localhost), with no path, query or user name."
	for _, raw := range []string{
		"http://vq.example.com", "https://u:p@x.com", "https://x.com/sub", "https://x.com/?a=1",
		"https://x.com/#f", "https://x.com#", "vq.example.com", "ftp://x.com", "https://", "http://localhost.example.com",
	} {
		_, err := FromEnv(hostedEnv(map[string]string{"VQ_PUBLIC_URL": raw}))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	for _, raw := range []string{"http://localhost:7878", "http://[::1]:7878"} {
		if _, err := FromEnv(hostedEnv(map[string]string{"VQ_PUBLIC_URL": raw})); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestHostedAnyAddr(t *testing.T) {
	if _, err := FromEnv(hostedEnv(map[string]string{"VQ_PUBLIC_URL": "https://vq.example.com", "VQ_ADDR": "0.0.0.0:8080"})); err != nil {
		t.Fatalf("hosted: %v", err)
	}
	if _, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": "0.0.0.0:8080"})); err == nil {
		t.Fatal("local mode accepted 0.0.0.0")
	}
}

func TestHostedAllowedHosts(t *testing.T) {
	c, err := FromEnv(hostedEnv(map[string]string{"VQ_PUBLIC_URL": "https://vq.example.com:8443"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.AllowedHosts(), ","); got != "localhost,127.0.0.1,::1,vq.example.com" {
		t.Fatalf("%s", got)
	}
}

func TestLocalUnchanged(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_PUBLIC_URL": "https://ignored.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicURL != nil || c.PublicHost() != "" || c.PublicHTTPS() {
		t.Fatalf("%+v", c.PublicURL)
	}
	if got := strings.Join(c.AllowedHosts(), ","); got != "localhost,127.0.0.1,::1" {
		t.Fatalf("%s", got)
	}
}

func TestClientIPHeader(t *testing.T) {
	for _, h := range []string{"X-Forwarded-For", "CF-Connecting-IP", "X-Real-IP"} {
		c, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_CLIENT_IP_HEADER": h}))
		if err != nil || c.ClientIPHeader != h {
			t.Errorf("%s: %v %q", h, err, c.ClientIPHeader)
		}
	}
	for _, h := range []string{"X Forwarded", "X-Forwarded-For:", "a,b", "é"} {
		_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_CLIENT_IP_HEADER": h}))
		if err == nil || !strings.Contains(err.Error(), "VQ_CLIENT_IP_HEADER must be a header name, such as X-Forwarded-For.") {
			t.Errorf("%q: %v", h, err)
		}
	}
}

func TestClientIPHeaderRedacted(t *testing.T) {
	if got := Redact("VQ_PUBLIC_URL", "https://vq.example.com"); got != "https://vq.example.com" {
		t.Fatalf("%q", got)
	}
	if got := Redact("VQ_CLIENT_IP_HEADER", "X-Forwarded-For"); got != "X-Forwarded-For" {
		t.Fatalf("%q", got)
	}
	if got := Redact("VQ_CLIENT_IP_HEADER", ""); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestBadValuesRejected(t *testing.T) {
	for k, v := range map[string]string{"VQ_MODE": "cloud", "VQ_LOG_FORMAT": "xml", "VQ_ADDR": "nope"} {
		if _, err := FromEnv(env(map[string]string{"HOME": "/h", k: v})); err == nil {
			t.Fatalf("%s=%s accepted", k, v)
		}
	}
}

func TestAllowedHosts(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"HOME": "/h"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.AllowedHosts(), ","); got != "localhost,127.0.0.1,::1" {
		t.Fatalf("%q", got)
	}
}

func TestBlobConfigDefaults(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/d"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.BlobBackend != "sqlite" || c.BlobDir != filepath.Join("/d", "attachments") || c.S3Region != "auto" {
		t.Fatalf("%+v", c)
	}
}

func TestBlobConfigS3Missing(t *testing.T) {
	_, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/d", "VQ_BLOB_STORE": "s3"}))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, v := range []string{"VQ_S3_ENDPOINT", "VQ_S3_BUCKET", "VQ_S3_ACCESS_KEY_ID", "VQ_S3_SECRET_ACCESS_KEY"} {
		if !strings.Contains(err.Error(), v) {
			t.Fatalf("%q not named in %v", v, err)
		}
	}
}

func TestBlobConfigS3Complete(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/d", "VQ_BLOB_STORE": "S3",
		"VQ_S3_ENDPOINT": "s3.example.com", "VQ_S3_BUCKET": "b", "VQ_S3_ACCESS_KEY_ID": "k", "VQ_S3_SECRET_ACCESS_KEY": "s"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.BlobBackend != "s3" || string(c.S3SecretAccessKey) != "s" || c.S3Region != "auto" {
		t.Fatalf("%+v", c)
	}
}

func TestBlobConfigUnknown(t *testing.T) {
	_, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/d", "VQ_BLOB_STORE": "ftp"}))
	if err == nil || !strings.Contains(err.Error(), "VQ_BLOB_STORE") {
		t.Fatalf("%v", err)
	}
}

func TestBlobDirMadeAbsolute(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"VQ_DATA_DIR": "/d", "VQ_BLOB_DIR": "rel/blobs"}))
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(c.BlobDir) || !strings.HasSuffix(c.BlobDir, filepath.Join("rel", "blobs")) {
		t.Fatalf("BlobDir %q", c.BlobDir)
	}
}

// VAQ-10: an address the Host check would refuse never boots.
func TestLocalRefusesLoopbackOutsideHostAllowlist(t *testing.T) {
	for _, addr := range []string{"127.0.0.2:7878", "127.1.2.3:7878", "[::ffff:127.0.0.2]:7878"} {
		_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": addr}))
		if err == nil || !strings.Contains(err.Error(), "localhost, 127.0.0.1 or ::1") {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}

// VAQ-11: the port is a number from 1 to 65535.
func TestAddrPortValidated(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:-1", "127.0.0.1:http", "127.0.0.1:"} {
		_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": addr}))
		if err == nil || !strings.Contains(err.Error(), "port") {
			t.Fatalf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.0.1:1", "127.0.0.1:65535"} {
		if _, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_ADDR": addr})); err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
	}
}

// VAQ-16: a misspelt level is an error, not a silent default.
func TestLogLevelValidated(t *testing.T) {
	for _, l := range []string{"debug", "INFO", "Warn", "error"} {
		if _, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_LOG_LEVEL": l})); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
	}
	_, err := FromEnv(env(map[string]string{"HOME": "/h", "VQ_LOG_LEVEL": "verbose"}))
	if err == nil || !strings.Contains(err.Error(), "VQ_LOG_LEVEL") {
		t.Fatalf("%v", err)
	}
}

func TestSecretIsRedactedEverywhere(t *testing.T) {
	c := Config{S3SecretAccessKey: Secret("hunter2-secret")}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "cfg", c, "key", c.S3SecretAccessKey)
	var jb bytes.Buffer
	slog.New(slog.NewJSONHandler(&jb, nil)).Info("cfg", "cfg", c, "key", c.S3SecretAccessKey)
	js, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "[redacted]") {
		t.Errorf("JSON should carry the placeholder, got %s", js)
	}
	outs := []string{string(js), jb.String(),
		fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c),
		fmt.Sprintf("%s", c.S3SecretAccessKey), fmt.Sprintf("%x", c.S3SecretAccessKey), fmt.Sprintf("%v", c.S3SecretAccessKey),
		buf.String(),
	}
	for _, o := range outs {
		if strings.Contains(o, "hunter2") || strings.Contains(o, "68756e") {
			t.Errorf("secret leaked: %s", o)
		}
	}
}

// R11: the CLI reads only the settings it uses. Local reads mode, address
// and data directory, refusing a bad one of those and ignoring the
// server-only log and blob settings; LocalWithBlobs (import) adds the blob
// settings and refuses a bad one; FromEnv (serve) checks everything.
func TestLocalReadsOnlyWhatTheCLIUses(t *testing.T) {
	serverOnly := map[string]string{
		"HOME": "/h", "VQ_DATA_DIR": "/data", "VQ_ADDR": "127.0.0.1:7999",
		"VQ_LOG_LEVEL": "verbose", "VQ_LOG_FORMAT": "xml", "VQ_BLOB_STORE": "s3",
	}
	c, err := Local(env(serverOnly))
	if err != nil {
		t.Fatalf("Local: %v", err)
	}
	if c.Mode != ModeLocal || c.Addr != "127.0.0.1:7999" || c.DataDir != "/data" || c.DBPath != filepath.Join("/data", "vaquero.db") {
		t.Fatalf("%+v", c)
	}
	if _, err := Local(env(map[string]string{"HOME": "/h", "VQ_ADDR": "0.0.0.0:7878"})); err == nil || !strings.Contains(err.Error(), "VQ_ADDR") {
		t.Fatalf("Local with a network address: %v", err)
	}
	if _, err := Local(env(map[string]string{"HOME": "/h", "VQ_MODE": "hosted"})); err == nil || !strings.Contains(err.Error(), "VQ_PUBLIC_URL") {
		t.Fatalf("Local accepted hosted mode without a public URL: %v", err)
	}

	_, err = LocalWithBlobs(env(serverOnly))
	if err == nil || !strings.Contains(err.Error(), "VQ_S3_ENDPOINT") || strings.Contains(err.Error(), "VQ_LOG") {
		t.Fatalf("LocalWithBlobs: %v", err)
	}
	logOnly := map[string]string{"HOME": "/h", "VQ_DATA_DIR": "/data", "VQ_LOG_LEVEL": "verbose", "VQ_BLOB_STORE": "dir"}
	if c, err := LocalWithBlobs(env(logOnly)); err != nil || c.BlobBackend != "dir" || c.BlobDir != filepath.Join("/data", "attachments") {
		t.Fatalf("LocalWithBlobs: %+v %v", c, err)
	}

	_, err = FromEnv(env(serverOnly))
	for _, name := range []string{"VQ_LOG_LEVEL", "VQ_LOG_FORMAT", "VQ_S3_ENDPOINT"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("FromEnv doesn't name %s: %v", name, err)
		}
	}
}

func TestS3EndpointRefusesUserinfo(t *testing.T) {
	const secret = "hunter2pass"
	base := map[string]string{"VQ_DATA_DIR": "/d", "VQ_BLOB_STORE": "s3", "VQ_S3_BUCKET": "b",
		"VQ_S3_ACCESS_KEY_ID": "k", "VQ_S3_SECRET_ACCESS_KEY": "s"}
	for _, ep := range []string{"user:" + secret + "@s3.example.com", "https://user:" + secret + "@s3.example.com/b", "@s3.example.com"} {
		m := map[string]string{"VQ_S3_ENDPOINT": ep}
		maps.Copy(m, base)
		_, err := FromEnv(env(m))
		if err == nil || !strings.Contains(err.Error(), "can't hold a user name or password") || strings.Contains(err.Error(), secret) {
			t.Fatalf("%q: %v", ep, err)
		}
	}
}
