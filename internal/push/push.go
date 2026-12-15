package push

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/camggould/tailwind/internal/config"
	"github.com/camggould/tailwind/internal/devicectl"
	"github.com/camggould/tailwind/internal/hooks"
	"github.com/camggould/tailwind/internal/ipa"
	"github.com/camggould/tailwind/internal/store"
)

type Options struct {
	ArtifactPath string
	AppSlug      string
	DisplayName  string
	Commit       string
	Branch       string
	Notes        string
	DeviceUDID   string
	OTAOnly      bool
	KeepReleases int
	ExportMethod string
	NotifyCmd    string
	WebhookURL   string
}

type Result struct {
	App            string        `json:"app"`
	Release        store.Release `json:"release"`
	PageURL        string        `json:"page_url"`
	ManifestURL    string        `json:"manifest_url"`
	LatestManifest string        `json:"latest_manifest_url"`
	IPAURL         string        `json:"ipa_url"`
	InstallURL     string        `json:"install_url"`
	LANInstalled   bool          `json:"lan_installed"`
	LANStatus      string        `json:"lan_status,omitempty"`
	PrunedReleases []string      `json:"pruned_releases,omitempty"`
	Warnings       []string      `json:"warnings,omitempty"`
}

type LANInstaller func(ctx context.Context, deviceUDID, ipaPath string) (installed bool, status string, err error)

func Publish(ctx context.Context, cfg config.Config, st *store.Store, opts Options, installer LANInstaller) (Result, error) {
	if strings.TrimSpace(opts.ArtifactPath) == "" {
		return Result{}, fmt.Errorf("artifact path is required")
	}

	artifactPath := opts.ArtifactPath
	info, err := os.Stat(artifactPath)
	if err != nil {
		return Result{}, fmt.Errorf("stat artifact: %w", err)
	}

	if info.IsDir() {
		if !strings.HasSuffix(strings.ToLower(artifactPath), ".xcarchive") {
			return Result{}, fmt.Errorf("expected an .ipa file or .xcarchive directory, got directory %s", artifactPath)
		}
		exportedIPA, cleanupDir, err := ipa.ExportXCArchive(ctx, artifactPath, opts.ExportMethod)
		if err != nil {
			return Result{}, err
		}
		defer os.RemoveAll(cleanupDir)
		artifactPath = exportedIPA
	}

	meta, err := ipa.Inspect(artifactPath)
	if err != nil {
		return Result{}, err
	}

	slug := strings.TrimSpace(opts.AppSlug)
	if slug == "" {
		slug = inferSlug(meta)
	} else {
		slug = config.NormalizeSlug(slug)
	}
	if err := config.ValidateSlug(slug); err != nil {
		return Result{}, err
	}

	displayName := strings.TrimSpace(opts.DisplayName)
	if displayName == "" {
		if appCfg, ok := cfg.Apps[slug]; ok && strings.TrimSpace(appCfg.Name) != "" {
			displayName = strings.TrimSpace(appCfg.Name)
		}
	}
	if displayName == "" {
		displayName = meta.DisplayName
	}

	deviceUDID := cfg.EffectiveDevice(slug, opts.DeviceUDID)
	now := time.Now().UTC()
	warnings := meta.Validate(deviceUDID, now)

	rel := store.Release{
		ID:                 store.NewReleaseID(now, opts.Commit),
		App:                slug,
		DisplayName:        displayName,
		BundleID:           meta.BundleID,
		ShortVersion:       meta.ShortVersion,
		BuildVersion:       meta.BuildVersion,
		MinOSVersion:       meta.MinOSVersion,
		TeamID:             meta.TeamID,
		TeamName:           meta.TeamName,
		ProfileName:        meta.ProfileName,
		ProfileType:        meta.ProfileType,
		ProfileExpiration:  meta.ProfileExpiration,
		APSEnvironment:     meta.APSEnvironment,
		ProvisionedDevices: meta.ProvisionedDevices,
		Commit:             strings.TrimSpace(opts.Commit),
		Branch:             strings.TrimSpace(opts.Branch),
		Notes:              strings.TrimSpace(opts.Notes),
		CreatedAt:          now,
		Warnings:           warnings,
	}

	saved, savedIPAPath, err := st.SaveRelease(artifactPath, rel)
	if err != nil {
		return Result{}, err
	}

	keep := cfg.EffectiveKeep(slug, opts.KeepReleases)
	pruned, _ := st.Prune(slug, keep)

	lanInstalled := false
	lanStatus := ""
	if opts.OTAOnly {
		lanStatus = "skipped (--ota-only)"
	} else if deviceUDID == "" {
		lanStatus = "skipped (no device configured)"
	} else {
		if installer == nil {
			installer = devicectl.TryInstallIPA
		}
		ok, status, lanErr := installer(ctx, deviceUDID, savedIPAPath)
		lanInstalled = ok
		lanStatus = status
		if lanErr != nil {
			warnings = append(warnings, fmt.Sprintf("LAN install failed (%v); build is still available via Tailscale OTA.", lanErr))
			if lanStatus == "" {
				lanStatus = lanErr.Error()
			}
		}
	}

	saved.LANInstalled = lanInstalled
	saved.LANDevice = deviceUDID
	saved.LANStatus = lanStatus
	saved.Warnings = warnings
	_ = st.WriteMetadata(saved)

	base := strings.TrimRight(cfg.BaseURL(), "/")
	pageURL := fmt.Sprintf("%s/apps/%s", base, slug)
	manifestURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, slug, saved.ID)
	latestManifestURL := fmt.Sprintf("%s/apps/%s/manifest.plist", base, slug)
	ipaURL := fmt.Sprintf("%s/apps/%s/releases/%s/app.ipa", base, slug, saved.ID)
	installURL := ipa.InstallURL(manifestURL)

	ev := hooks.Event{
		App:          slug,
		ReleaseID:    saved.ID,
		BundleID:     saved.BundleID,
		DisplayName:  saved.DisplayName,
		Version:      saved.ShortVersion,
		Build:        saved.BuildVersion,
		Commit:       saved.Commit,
		Branch:       saved.Branch,
		Notes:        saved.Notes,
		PageURL:      pageURL,
		ManifestURL:  manifestURL,
		IPAURL:       ipaURL,
		InstallURL:   installURL,
		LANInstalled: lanInstalled,
	}

	if notifyCmd := cfg.EffectiveNotifyCmd(slug, opts.NotifyCmd); notifyCmd != "" {
		if err := hooks.RunNotifyCmd(ctx, notifyCmd, ev); err != nil {
			warnings = append(warnings, err.Error())
		}
	}
	if webhookURL := cfg.EffectiveWebhookURL(slug, opts.WebhookURL); webhookURL != "" {
		if err := hooks.SendWebhook(ctx, webhookURL, ev); err != nil {
			warnings = append(warnings, err.Error())
		}
	}

	if len(warnings) != len(saved.Warnings) {
		saved.Warnings = warnings
		_ = st.WriteMetadata(saved)
	}

	return Result{
		App:            slug,
		Release:        saved,
		PageURL:        pageURL,
		ManifestURL:    manifestURL,
		LatestManifest: latestManifestURL,
		IPAURL:         ipaURL,
		InstallURL:     installURL,
		LANInstalled:   lanInstalled,
		LANStatus:      lanStatus,
		PrunedReleases: pruned,
		Warnings:       warnings,
	}, nil
}

func inferSlug(meta ipa.Metadata) string {
	if s := config.NormalizeSlug(meta.DisplayName); s != "" {
		return s
	}
	if meta.BundleID != "" {
		parts := strings.Split(meta.BundleID, ".")
		if s := config.NormalizeSlug(parts[len(parts)-1]); s != "" {
			return s
		}
		if s := config.NormalizeSlug(meta.BundleID); s != "" {
			return s
		}
	}
	return config.NormalizeSlug(strings.TrimSuffix(filepath.Base(meta.AppDirName), ".app"))
}
