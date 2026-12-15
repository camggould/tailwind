package config

import (
	"path/filepath"
	"testing"
)

func TestSaveLoadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	in := Config{
		TailscaleHost: "macbook.tail1234.ts.net.",
		HTTPSPort:     8787,
		LocalPort:     8787,
		DefaultDevice: "00008110-0011223344556677",
		KeepReleases:  5,
		NotifyCmd:     "echo pushed",
		WebhookURL:    "https://example.com/hook",
		Apps: map[string]AppConfig{
			"demo-app": {
				Name:         "Demo App",
				DeviceUDID:   "00008160-OVERRIDE",
				KeepReleases: 3,
				NotifyCmd:    "echo demo",
			},
		},
	}

	if err := SaveTo(path, in); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}
	got, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}

	if got.TailscaleHost != "macbook.tail1234.ts.net" {
		t.Fatalf("expected trimmed TailscaleHost, got %q", got.TailscaleHost)
	}
	if got.BaseURL() != "https://macbook.tail1234.ts.net:8787" {
		t.Fatalf("unexpected BaseURL: %q", got.BaseURL())
	}
	if got.EffectiveDevice("demo-app", "") != "00008160-OVERRIDE" {
		t.Fatalf("expected app override device, got %q", got.EffectiveDevice("demo-app", ""))
	}
	if got.EffectiveDevice("demo-app", "0000-FLAG") != "0000-FLAG" {
		t.Fatalf("expected flag override device")
	}
	if got.EffectiveDevice("other", "") != "00008110-0011223344556677" {
		t.Fatalf("expected default device fallback")
	}
	if got.EffectiveKeep("demo-app", 0) != 3 {
		t.Fatalf("expected app keep=3, got %d", got.EffectiveKeep("demo-app", 0))
	}
	if got.EffectiveKeep("other", 0) != 5 {
		t.Fatalf("expected global keep=5, got %d", got.EffectiveKeep("other", 0))
	}
	if got.EffectiveNotifyCmd("demo-app", "") != "echo demo" {
		t.Fatalf("expected app notify cmd override")
	}
	if got.EffectiveWebhookURL("demo-app", "") != "https://example.com/hook" {
		t.Fatalf("expected global webhook fallback")
	}
}

func TestBaseURLPort443AndLocalFallback(t *testing.T) {
	c443 := Config{TailscaleHost: "host.ts.net", HTTPSPort: 443, LocalPort: 8787}
	if got := c443.BaseURL(); got != "https://host.ts.net" {
		t.Fatalf("expected no :443 suffix, got %q", got)
	}
	cLocal := Config{LocalPort: 9000, HTTPSPort: 8787}
	if got := cLocal.BaseURL(); got != "http://127.0.0.1:9000" {
		t.Fatalf("expected local fallback, got %q", got)
	}
}

func TestSlugValidationAndNormalization(t *testing.T) {
	if got := NormalizeSlug("My iOS App!!"); got != "my-ios-app" {
		t.Fatalf("unexpected normalized slug: %q", got)
	}
	if err := ValidateSlug("my-app"); err != nil {
		t.Fatalf("expected valid slug: %v", err)
	}
	for _, bad := range []string{"", "../etc", "MyApp", "a/b", "-bad"} {
		if err := ValidateSlug(bad); err == nil {
			t.Fatalf("expected invalid slug error for %q", bad)
		}
	}
}
