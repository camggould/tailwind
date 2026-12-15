package ipa

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildTestIPA(t *testing.T, infoPlist []byte, mobileProvision []byte, extraFiles map[string][]byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "TestApp.ipa")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name string, body []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if infoPlist != nil {
		add("Payload/Demo.app/Info.plist", infoPlist)
	}
	if mobileProvision != nil {
		add("Payload/Demo.app/embedded.mobileprovision", mobileProvision)
	}
	for k, v := range extraFiles {
		add(k, v)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRenderManifestAndInstallURL(t *testing.T) {
	manifestBytes, err := RenderManifest(ManifestInput{
		IPAURL:        "https://host.tail.ts.net:8787/apps/demo/releases/1/app.ipa?a=1&b=2",
		BundleID:      "com.example.demo",
		BundleVersion: "1.2.3",
		Title:         "Demo & Friends <Beta>",
	})
	if err != nil {
		t.Fatalf("RenderManifest failed: %v", err)
	}

	// Verify XML is strictly well-formed.
	dec := xml.NewDecoder(bytes.NewReader(manifestBytes))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("manifest XML invalid: %v\n%s", err, string(manifestBytes))
		}
	}

	s := string(manifestBytes)
	if !strings.Contains(s, "app.ipa?a=1&amp;b=2") {
		t.Fatalf("expected XML-escaped ampersand in URL:\n%s", s)
	}
	if !strings.Contains(s, "Demo &amp; Friends &lt;Beta&gt;") {
		t.Fatalf("expected XML-escaped title:\n%s", s)
	}

	manifestURL := "https://host.tail.ts.net:8787/apps/demo/releases/1/manifest.plist?x=1&y=2"
	installURL := InstallURL(manifestURL)
	if !strings.HasPrefix(installURL, "itms-services://?action=download-manifest&url=") {
		t.Fatalf("unexpected install URL: %s", installURL)
	}
	parsed, err := url.Parse(installURL)
	if err != nil {
		t.Fatalf("parse install URL: %v", err)
	}
	if got := parsed.Query().Get("url"); got != manifestURL {
		t.Fatalf("decoded manifest url mismatch: got %q want %q", got, manifestURL)
	}
}

func TestInspectIPA_XMLAndCMSProvision(t *testing.T) {
	infoXML := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.example.demo</string>
  <key>CFBundleDisplayName</key><string>Demo App</string>
  <key>CFBundleShortVersionString</key><string>2.1.0</string>
  <key>CFBundleVersion</key><string>42</string>
  <key>MinimumOSVersion</key><string>17.0</string>
</dict></plist>`

	nestedExtXML := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.example.demo.widget</string>
  <key>CFBundleDisplayName</key><string>Widget</string>
</dict></plist>`

	provXML := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Name</key><string>Demo AdHoc</string>
  <key>TeamName</key><string>Example LLC</string>
  <key>TeamIdentifier</key><array><string>ABCDE12345</string></array>
  <key>ExpirationDate</key><date>2030-01-01T00:00:00Z</date>
  <key>ProvisionedDevices</key><array>
    <string>00008110-0011223344556677</string>
    <string>00008160-OTHERDEVICE</string>
  </array>
  <key>Entitlements</key><dict>
    <key>get-task-allow</key><false/>
    <key>aps-environment</key><string>production</string>
  </dict>
</dict></plist>`

	// Simulate DER CMS wrapper bytes before and after XML plist.
	cmsWrapped := append([]byte{0x30, 0x82, 0x10, 0x00, 0x06, 0x09}, []byte(provXML)...)
	cmsWrapped = append(cmsWrapped, []byte{0x00, 0x01, 0x02, 0x03}...)

	ipaPath := buildTestIPA(t, []byte(infoXML), cmsWrapped, map[string][]byte{
		"Payload/Demo.app/PlugIns/Widget.appex/Info.plist": []byte(nestedExtXML),
	})

	meta, err := Inspect(ipaPath)
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if meta.BundleID != "com.example.demo" {
		t.Fatalf("got bundle id %q, want com.example.demo", meta.BundleID)
	}
	if meta.DisplayName != "Demo App" || meta.ShortVersion != "2.1.0" || meta.BuildVersion != "42" {
		t.Fatalf("unexpected Info.plist metadata: %+v", meta)
	}
	if meta.TeamID != "ABCDE12345" || meta.ProfileType != ProfileTypeAdHoc {
		t.Fatalf("unexpected profile metadata: %+v", meta)
	}
	if meta.APSEnvironment != "production" {
		t.Fatalf("expected aps-environment=production, got %q", meta.APSEnvironment)
	}
	if len(meta.ProvisionedDevices) != 2 {
		t.Fatalf("expected 2 provisioned devices, got %d", len(meta.ProvisionedDevices))
	}

	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	if warns := meta.Validate("00008110-0011223344556677", now); len(warns) != 0 {
		t.Fatalf("expected zero warnings for valid device, got %v", warns)
	}
	if warns := meta.Validate("00008160-UNLISTED", now); len(warns) != 1 {
		t.Fatalf("expected 1 warning for unlisted device, got %v", warns)
	}
	expiredNow := time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC)
	if warns := meta.Validate("00008110-0011223344556677", expiredNow); len(warns) != 1 {
		t.Fatalf("expected 1 warning for expired profile, got %v", warns)
	}
}

func TestInspectIPA_BinaryPlistAndProfileTypes(t *testing.T) {
	if _, err := exec.LookPath("plutil"); err != nil {
		t.Skip("plutil not available")
	}
	infoXML := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>com.example.bin</string>
  <key>CFBundleName</key><string>BinApp</string>
  <key>CFBundleShortVersionString</key><string>0.9.0</string>
  <key>CFBundleVersion</key><string>7</string>
</dict></plist>`
	cmd := exec.Command("plutil", "-convert", "binary1", "-o", "-", "-")
	cmd.Stdin = strings.NewReader(infoXML)
	binPlist, err := cmd.Output()
	if err != nil {
		t.Fatalf("plutil binary1 failed: %v", err)
	}
	if !bytes.HasPrefix(binPlist, []byte("bplist")) {
		t.Fatalf("expected bplist header")
	}

	appStoreProv := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Name</key><string>App Store Profile</string>
  <key>TeamIdentifier</key><array><string>TEAM99</string></array>
  <key>Entitlements</key><dict>
    <key>get-task-allow</key><false/>
  </dict>
</dict></plist>`

	ipaPath := buildTestIPA(t, binPlist, []byte(appStoreProv), nil)
	meta, err := Inspect(ipaPath)
	if err != nil {
		t.Fatalf("Inspect binary plist IPA failed: %v", err)
	}
	if meta.BundleID != "com.example.bin" || meta.DisplayName != "BinApp" {
		t.Fatalf("unexpected binary plist metadata: %+v", meta)
	}
	if meta.ProfileType != ProfileTypeAppStore {
		t.Fatalf("expected app-store profile type, got %q", meta.ProfileType)
	}
	warns := meta.Validate("0000-ANY", time.Now())
	if len(warns) == 0 || !strings.Contains(warns[0], "App Store") {
		t.Fatalf("expected App Store warning, got %v", warns)
	}
}
