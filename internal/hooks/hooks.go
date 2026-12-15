package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Event struct {
	App          string `json:"app"`
	ReleaseID    string `json:"release_id"`
	BundleID     string `json:"bundle_id"`
	DisplayName  string `json:"display_name"`
	Version      string `json:"version"`
	Build        string `json:"build"`
	Commit       string `json:"commit,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Notes        string `json:"notes,omitempty"`
	PageURL      string `json:"page_url"`
	ManifestURL  string `json:"manifest_url"`
	IPAURL       string `json:"ipa_url"`
	InstallURL   string `json:"install_url"`
	LANInstalled bool   `json:"lan_installed"`
}

func RunNotifyCmd(ctx context.Context, command string, ev Event) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "/bin/sh", "-c", command)
	cmd.Env = append(os.Environ(),
		"TAILWIND_APP="+ev.App,
		"TAILWIND_RELEASE_ID="+ev.ReleaseID,
		"TAILWIND_BUNDLE_ID="+ev.BundleID,
		"TAILWIND_VERSION="+ev.Version,
		"TAILWIND_BUILD="+ev.Build,
		"TAILWIND_SHA="+ev.Commit,
		"TAILWIND_BRANCH="+ev.Branch,
		"TAILWIND_NOTES="+ev.Notes,
		"TAILWIND_PAGE_URL="+ev.PageURL,
		"TAILWIND_MANIFEST_URL="+ev.ManifestURL,
		"TAILWIND_IPA_URL="+ev.IPAURL,
		"TAILWIND_INSTALL_URL="+ev.InstallURL,
		"TAILWIND_LAN_INSTALLED="+strconv.FormatBool(ev.LANInstalled),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("notify-cmd failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func SendWebhook(ctx context.Context, webhookURL string, ev Event) error {
	webhookURL = strings.TrimSpace(webhookURL)
	if webhookURL == "" {
		return nil
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tailwind")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("webhook request failed: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
