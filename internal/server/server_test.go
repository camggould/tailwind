package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/camggould/tailwind/internal/config"
	"github.com/camggould/tailwind/internal/push"
	"github.com/camggould/tailwind/internal/store"
)

func createSampleIPA(t *testing.T, bundleID, name, shortVer, buildVer string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	info := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>` + bundleID + `</string>
  <key>CFBundleDisplayName</key><string>` + name + `</string>
  <key>CFBundleShortVersionString</key><string>` + shortVer + `</string>
  <key>CFBundleVersion</key><string>` + buildVer + `</string>
</dict></plist>`
	prov := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Name</key><string>AdHoc Profile</string>
  <key>TeamIdentifier</key><array><string>TEAM123</string></array>
  <key>ExpirationDate</key><date>2030-01-01T00:00:00Z</date>
  <key>ProvisionedDevices</key><array><string>00008160-TEST</string></array>
  <key>Entitlements</key><dict><key>get-task-allow</key><false/></dict>
</dict></plist>`

	for k, v := range map[string]string{
		"Payload/Demo.app/Info.plist":               info,
		"Payload/Demo.app/embedded.mobileprovision": prov,
		"Payload/Demo.app/Demo":                     strings.Repeat("0123456789ABCDEF", 256),
	} {
		w, err := zw.Create(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestServerEndpointsRangeManifestAndHooks(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var webhookPayloads []map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		webhookPayloads = append(webhookPayloads, m)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hookSrv.Close()

	notifyOut := filepath.Join(t.TempDir(), "notify.txt")

	cfg := config.Config{
		TailscaleHost: "mac.tail1234.ts.net",
		HTTPSPort:     8787,
		LocalPort:     8787,
		KeepReleases:  5,
		DefaultDevice: "00008160-TEST",
		NotifyCmd:     `printf "%s|%s|%s" "$TAILWIND_APP" "$TAILWIND_SHA" "$TAILWIND_LAN_INSTALLED" > ` + notifyOut,
		WebhookURL:    hookSrv.URL,
	}

	srv := New(cfg, st)
	srv.Installer = func(ctx context.Context, deviceUDID, ipaPath string) (bool, string, error) {
		return false, "unavailable on LAN", nil
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Health check
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: status=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// 2. Upload release 1 via multipart/form-data
	ipa1 := createSampleIPA(t, "com.example.demo", "Demo", "1.0.0", "1")
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, err := mw.CreateFormFile("file", "Demo.ipa")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(ipa1)
	_ = mw.WriteField("commit", "1111111")
	_ = mw.WriteField("branch", "main")
	_ = mw.WriteField("notes", "First build")
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/apps/demo/releases", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 201, got %d: %s", resp.StatusCode, string(body))
	}
	var pushRes push.Result
	if err := json.NewDecoder(resp.Body).Decode(&pushRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if pushRes.App != "demo" || pushRes.Release.Commit != "1111111" {
		t.Fatalf("unexpected push result: %+v", pushRes)
	}
	if !strings.HasPrefix(pushRes.InstallURL, "itms-services://?action=download-manifest&url=https%3A%2F%2Fmac.tail1234.ts.net%3A8787%2F") {
		t.Fatalf("unexpected install URL: %s", pushRes.InstallURL)
	}

	// Verify notify-cmd and webhook ran
	notifyData, err := os.ReadFile(notifyOut)
	if err != nil {
		t.Fatalf("expected notify hook output: %v", err)
	}
	if string(notifyData) != "demo|1111111|false" {
		t.Fatalf("unexpected notify output: %q", string(notifyData))
	}
	mu.Lock()
	if len(webhookPayloads) != 1 || webhookPayloads[0]["app"] != "demo" {
		t.Fatalf("expected 1 webhook payload for demo, got %+v", webhookPayloads)
	}
	mu.Unlock()

	// 3. Upload release 2 via raw binary body
	ipa2 := createSampleIPA(t, "com.example.demo", "Demo", "1.1.0", "2")
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/apps/demo/releases?commit=2222222&ota_only=1&notes=Second", bytes.NewReader(ipa2))
	req2.Header.Set("Content-Type", "application/octet-stream")
	resp, err = http.DefaultClient.Do(req2)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("raw binary upload failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// 4. Verify Safari dashboard & app page render both latest and rollback release
	resp, err = http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / failed: %v", err)
	}
	indexBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(indexBody), "Demo") || !strings.Contains(string(indexBody), "itms-services://") {
		t.Fatalf("index HTML missing expected content:\n%s", string(indexBody))
	}

	resp, err = http.Get(ts.URL + "/apps/demo")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps/demo failed: %v", err)
	}
	appBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(appBody), "1.1.0") || !strings.Contains(string(appBody), "Previous Releases") || !strings.Contains(string(appBody), "1.0.0") {
		t.Fatalf("app page HTML missing latest or rollback release:\n%s", string(appBody))
	}

	// 5. Verify manifest.plist headers and body
	resp, err = http.Get(ts.URL + "/apps/demo/manifest.plist")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET manifest failed: %v", err)
	}
	manifestBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/xml") {
		t.Fatalf("unexpected manifest content-type: %q", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", resp.Header.Get("Cache-Control"))
	}
	if !strings.Contains(string(manifestBody), "https://mac.tail1234.ts.net:8787/apps/demo/releases/") || !strings.Contains(string(manifestBody), "com.example.demo") {
		t.Fatalf("unexpected manifest body:\n%s", string(manifestBody))
	}

	// 6. Verify HTTP Range + Content-Length on .ipa
	rangeReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/apps/demo/app.ipa", nil)
	rangeReq.Header.Set("Range", "bytes=0-31")
	resp, err = http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	chunk, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", resp.StatusCode)
	}
	if len(chunk) != 32 || !bytes.Equal(chunk, ipa2[:32]) {
		t.Fatalf("range bytes mismatch: got %d bytes", len(chunk))
	}
	if resp.Header.Get("Accept-Ranges") != "bytes" || !strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes 0-31/") {
		t.Fatalf("unexpected range headers: Accept-Ranges=%q Content-Range=%q", resp.Header.Get("Accept-Ranges"), resp.Header.Get("Content-Range"))
	}

	// 7. Verify DELETE release
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/apps/demo/releases/"+pushRes.Release.ID, nil)
	resp, err = http.DefaultClient.Do(delReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE release failed: %v", err)
	}
	resp.Body.Close()
}
