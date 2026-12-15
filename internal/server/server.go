package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/camggould/tailwind/internal/config"
	"github.com/camggould/tailwind/internal/ipa"
	"github.com/camggould/tailwind/internal/push"
	"github.com/camggould/tailwind/internal/store"
)

type Server struct {
	Config       config.Config
	ConfigLoader func() config.Config
	Store        *store.Store
	Installer    push.LANInstaller
}

func New(cfg config.Config, st *store.Store) *Server {
	return &Server{
		Config: cfg,
		Store:  st,
	}
}

func (s *Server) currentConfig() config.Config {
	if s.ConfigLoader != nil {
		return s.ConfigLoader()
	}
	return s.Config
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /apps/{slug}", s.handleAppPage)
	mux.HandleFunc("GET /apps/{slug}/manifest.plist", s.handleLatestManifest)
	mux.HandleFunc("GET /apps/{slug}/app.ipa", s.handleLatestIPA)
	mux.HandleFunc("HEAD /apps/{slug}/app.ipa", s.handleLatestIPA)
	mux.HandleFunc("GET /apps/{slug}/releases/{id}/manifest.plist", s.handleReleaseManifest)
	mux.HandleFunc("GET /apps/{slug}/releases/{id}/app.ipa", s.handleReleaseIPA)
	mux.HandleFunc("HEAD /apps/{slug}/releases/{id}/app.ipa", s.handleReleaseIPA)

	mux.HandleFunc("GET /api/status", s.handleAPIStatus)
	mux.HandleFunc("GET /api/apps/{slug}/releases", s.handleAPIListReleases)
	mux.HandleFunc("POST /api/apps/{slug}/releases", s.handleAPICreateRelease)
	mux.HandleFunc("DELETE /api/apps/{slug}/releases/{id}", s.handleAPIDeleteRelease)
	return mux
}

func (s *Server) baseURLForRequest(r *http.Request) string {
	cfg := s.currentConfig()
	if strings.TrimSpace(cfg.TailscaleHost) != "" {
		return strings.TrimRight(cfg.BaseURL(), "/")
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", cfg.LocalPort)
	}
	return scheme + "://" + host
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "tailwind"})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps()
	if err != nil {
		http.Error(w, "failed to list apps", http.StatusInternalServerError)
		return
	}
	base := s.baseURLForRequest(r)

	type appRow struct {
		store.AppSummary
		InstallURL string
	}
	rows := make([]appRow, 0, len(apps))
	for _, a := range apps {
		manifestURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, a.Slug, a.Latest.ID)
		rows = append(rows, appRow{
			AppSummary: a,
			InstallURL: ipa.InstallURL(manifestURL),
		})
	}

	cfg := s.currentConfig()
	var buf bytes.Buffer
	err = indexTmpl.Execute(&buf, map[string]any{
		"Host": cfg.TailscaleHost,
		"Apps": rows,
	})
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleAppPage(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := config.ValidateSlug(slug); err != nil {
		http.NotFound(w, r)
		return
	}
	releases, err := s.Store.ListReleases(slug)
	if err != nil || len(releases) == 0 {
		http.NotFound(w, r)
		return
	}

	base := s.baseURLForRequest(r)
	latest := releases[0]
	manifestURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, slug, latest.ID)
	ipaURL := fmt.Sprintf("%s/apps/%s/releases/%s/app.ipa", base, slug, latest.ID)

	type olderRow struct {
		Release    store.Release
		InstallURL string
	}
	older := make([]olderRow, 0, len(releases)-1)
	for _, rel := range releases[1:] {
		mURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, slug, rel.ID)
		older = append(older, olderRow{
			Release:    rel,
			InstallURL: ipa.InstallURL(mURL),
		})
	}

	displayName := latest.DisplayName
	if displayName == "" {
		displayName = slug
	}

	cfg := s.currentConfig()
	var buf bytes.Buffer
	err = appTmpl.Execute(&buf, map[string]any{
		"Host":        cfg.TailscaleHost,
		"Slug":        slug,
		"DisplayName": displayName,
		"Latest":      latest,
		"ManifestURL": manifestURL,
		"IPAURL":      ipaURL,
		"InstallURL":  ipa.InstallURL(manifestURL),
		"Older":       older,
	})
	if err != nil {
		http.Error(w, "render error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleLatestManifest(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	rel, err := s.Store.LatestRelease(slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveManifest(w, r, slug, *rel)
}

func (s *Server) handleReleaseManifest(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	id := r.PathValue("id")
	rel, err := s.Store.GetRelease(slug, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveManifest(w, r, slug, rel)
}

func (s *Server) serveManifest(w http.ResponseWriter, r *http.Request, slug string, rel store.Release) {
	base := s.baseURLForRequest(r)
	ipaURL := fmt.Sprintf("%s/apps/%s/releases/%s/app.ipa", base, slug, rel.ID)
	version := rel.ShortVersion
	if version == "" {
		version = rel.BuildVersion
	}
	title := rel.DisplayName
	if title == "" {
		title = slug
	}
	data, err := ipa.RenderManifest(ipa.ManifestInput{
		IPAURL:        ipaURL,
		BundleID:      rel.BundleID,
		BundleVersion: version,
		Title:         title,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleLatestIPA(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	rel, err := s.Store.LatestRelease(slug)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.serveIPA(w, r, slug, rel.ID)
}

func (s *Server) handleReleaseIPA(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	id := r.PathValue("id")
	s.serveIPA(w, r, slug, id)
}

func (s *Server) serveIPA(w http.ResponseWriter, r *http.Request, slug, id string) {
	ipaPath, err := s.Store.IPAPath(slug, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(ipaPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.ipa"`, slug, id))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, slug+".ipa", st.ModTime(), f)
}

func (s *Server) handleAPIStatus(w http.ResponseWriter, r *http.Request) {
	apps, err := s.Store.ListApps()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	base := s.baseURLForRequest(r)
	type appStatus struct {
		store.AppSummary
		PageURL     string `json:"page_url"`
		ManifestURL string `json:"manifest_url"`
		IPAURL      string `json:"ipa_url"`
		InstallURL  string `json:"install_url"`
	}
	out := make([]appStatus, 0, len(apps))
	for _, a := range apps {
		mURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, a.Slug, a.Latest.ID)
		out = append(out, appStatus{
			AppSummary:  a,
			PageURL:     fmt.Sprintf("%s/apps/%s", base, a.Slug),
			ManifestURL: mURL,
			IPAURL:      fmt.Sprintf("%s/apps/%s/releases/%s/app.ipa", base, a.Slug, a.Latest.ID),
			InstallURL:  ipa.InstallURL(mURL),
		})
	}
	cfg := s.currentConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"tailscale_host": cfg.TailscaleHost,
		"base_url":       base,
		"local_port":     cfg.LocalPort,
		"https_port":     cfg.HTTPSPort,
		"default_device": cfg.DefaultDevice,
		"apps":           out,
	})
}

func (s *Server) handleAPIListReleases(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := config.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	releases, err := s.Store.ListReleases(slug)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if releases == nil {
		releases = []store.Release{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"app":      slug,
		"releases": releases,
	})
}

func (s *Server) handleAPICreateRelease(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := config.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	opts := push.Options{
		AppSlug:    slug,
		DisplayName: r.URL.Query().Get("name"),
		Commit:     r.URL.Query().Get("commit"),
		Branch:     r.URL.Query().Get("branch"),
		Notes:      r.URL.Query().Get("notes"),
		DeviceUDID: r.URL.Query().Get("device"),
		OTAOnly:    parseBoolQuery(r.URL.Query().Get("ota_only")),
		NotifyCmd:  r.URL.Query().Get("notify_cmd"),
		WebhookURL: r.URL.Query().Get("webhook_url"),
	}
	if k, err := strconv.Atoi(r.URL.Query().Get("keep")); err == nil && k > 0 {
		opts.KeepReleases = k
	}

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var cleanupPath string
	defer func() {
		if cleanupPath != "" {
			os.Remove(cleanupPath)
		}
	}()

	switch {
	case strings.HasPrefix(ct, "application/json"):
		var body struct {
			Path         string `json:"path"`
			Name         string `json:"name"`
			Commit       string `json:"commit"`
			Branch       string `json:"branch"`
			Notes        string `json:"notes"`
			Device       string `json:"device"`
			OTAOnly      bool   `json:"ota_only"`
			KeepReleases int    `json:"keep_releases"`
			ExportMethod string `json:"export_method"`
			NotifyCmd    string `json:"notify_cmd"`
			WebhookURL   string `json:"webhook_url"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
		opts.ArtifactPath = body.Path
		if body.Name != "" {
			opts.DisplayName = body.Name
		}
		if body.Commit != "" {
			opts.Commit = body.Commit
		}
		if body.Branch != "" {
			opts.Branch = body.Branch
		}
		if body.Notes != "" {
			opts.Notes = body.Notes
		}
		if body.Device != "" {
			opts.DeviceUDID = body.Device
		}
		if body.OTAOnly {
			opts.OTAOnly = true
		}
		if body.KeepReleases > 0 {
			opts.KeepReleases = body.KeepReleases
		}
		if body.ExportMethod != "" {
			opts.ExportMethod = body.ExportMethod
		}
		if body.NotifyCmd != "" {
			opts.NotifyCmd = body.NotifyCmd
		}
		if body.WebhookURL != "" {
			opts.WebhookURL = body.WebhookURL
		}

	case strings.HasPrefix(ct, "multipart/form-data"):
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "missing multipart field 'file'")
			return
		}
		defer file.Close()

		tmpPath, err := saveTempUpload(file)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		cleanupPath = tmpPath
		opts.ArtifactPath = tmpPath

		if v := r.FormValue("name"); v != "" {
			opts.DisplayName = v
		}
		if v := r.FormValue("commit"); v != "" {
			opts.Commit = v
		}
		if v := r.FormValue("branch"); v != "" {
			opts.Branch = v
		}
		if v := r.FormValue("notes"); v != "" {
			opts.Notes = v
		}
		if v := r.FormValue("device"); v != "" {
			opts.DeviceUDID = v
		}
		if v := r.FormValue("ota_only"); v != "" {
			opts.OTAOnly = parseBoolQuery(v)
		}
		if k, err := strconv.Atoi(r.FormValue("keep_releases")); err == nil && k > 0 {
			opts.KeepReleases = k
		}
		if v := r.FormValue("notify_cmd"); v != "" {
			opts.NotifyCmd = v
		}
		if v := r.FormValue("webhook_url"); v != "" {
			opts.WebhookURL = v
		}

	default:
		tmpPath, err := saveTempUpload(r.Body)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		cleanupPath = tmpPath
		opts.ArtifactPath = tmpPath
	}

	cfg := s.currentConfig()
	res, err := push.Publish(r.Context(), cfg, s.Store, opts, s.Installer)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleAPIDeleteRelease(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	id := r.PathValue("id")
	if err := s.Store.DeleteRelease(slug, id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeJSONError(w, http.StatusNotFound, "release not found")
			return
		}
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "app": slug, "id": id})
}

func saveTempUpload(r io.Reader) (string, error) {
	tmp, err := os.CreateTemp("", "tailwind-upload-*.ipa")
	if err != nil {
		return "", fmt.Errorf("create temp upload: %w", err)
	}
	name := tmp.Name()
	n, err := io.Copy(tmp, r)
	if err != nil {
		tmp.Close()
		os.Remove(name)
		return "", fmt.Errorf("save upload: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return "", err
	}
	if n == 0 {
		os.Remove(name)
		return "", fmt.Errorf("empty upload body")
	}
	return name, nil
}

func parseBoolQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "y":
		return true
	default:
		return false
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		http.Error(w, "json encode error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
