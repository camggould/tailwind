package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/camggould/tailwind/internal/config"
	"github.com/camggould/tailwind/internal/push"
)

func TestReorderArgs(t *testing.T) {
	got := reorderArgs(
		[]string{"./App.ipa", "--app", "demo", "--ota-only", "--json", "--notes=hello"},
		map[string]bool{"ota-only": true, "json": true},
	)
	want := []string{"--app", "demo", "--ota-only", "--json", "--notes=hello", "./App.ipa"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reorderArgs:\n got %v\nwant %v", got, want)
	}
}

func TestCLIPushJSON(t *testing.T) {
	cfgDir := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("TAILWIND_CONFIG_DIR", cfgDir)
	t.Setenv("TAILWIND_DATA_DIR", dataDir)

	cfg := config.Default()
	cfg.TailscaleHost = "mac.tail1234.ts.net"
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	ipaPath := filepath.Join(t.TempDir(), "Demo.ipa")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("Payload/Demo.app/Info.plist")
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.example.demo</string>
  <key>CFBundleDisplayName</key><string>Demo</string>
  <key>CFBundleShortVersionString</key><string>1.0.0</string>
  <key>CFBundleVersion</key><string>1</string>
</dict></plist>`))
	_ = zw.Close()
	if err := os.WriteFile(ipaPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"push", ipaPath, "--app", "demo", "--commit", "abcdef123", "--ota-only", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d; stderr=%s", code, stderr.String())
	}

	var res push.Result
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, stdout.String())
	}
	if res.App != "demo" || res.Release.Commit != "abcdef123" {
		t.Fatalf("unexpected CLI push result: %+v", res)
	}
	if res.PageURL != "https://mac.tail1234.ts.net:8787/apps/demo" {
		t.Fatalf("unexpected page URL: %q", res.PageURL)
	}
	// Unsigned test IPA should produce a warning about missing embedded.mobileprovision.
	if len(res.Warnings) == 0 {
		t.Fatalf("expected warning for missing mobileprovision")
	}
}
