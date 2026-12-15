package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/camggould/tailwind/internal/config"
)

var releaseIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,80}$`)

type Release struct {
	ID                 string     `json:"id"`
	App                string     `json:"app"`
	DisplayName        string     `json:"display_name"`
	BundleID           string     `json:"bundle_id"`
	ShortVersion       string     `json:"short_version"`
	BuildVersion       string     `json:"build_version"`
	MinOSVersion       string     `json:"min_os_version,omitempty"`
	TeamID             string     `json:"team_id,omitempty"`
	TeamName           string     `json:"team_name,omitempty"`
	ProfileName        string     `json:"profile_name,omitempty"`
	ProfileType        string     `json:"profile_type,omitempty"`
	ProfileExpiration  *time.Time `json:"profile_expiration,omitempty"`
	APSEnvironment     string     `json:"aps_environment,omitempty"`
	ProvisionedDevices []string   `json:"provisioned_devices,omitempty"`
	Commit             string     `json:"commit,omitempty"`
	Branch             string     `json:"branch,omitempty"`
	Notes              string     `json:"notes,omitempty"`
	SizeBytes          int64      `json:"size_bytes"`
	SHA256             string     `json:"sha256"`
	CreatedAt          time.Time  `json:"created_at"`
	Warnings           []string   `json:"warnings,omitempty"`
	LANInstalled       bool       `json:"lan_installed"`
	LANDevice          string     `json:"lan_device,omitempty"`
	LANStatus          string     `json:"lan_status,omitempty"`
}

type AppSummary struct {
	Slug         string   `json:"slug"`
	DisplayName  string   `json:"display_name"`
	BundleID     string   `json:"bundle_id"`
	ReleaseCount int      `json:"release_count"`
	Latest       *Release `json:"latest,omitempty"`
}

type Store struct {
	Root string
}

func OpenDefault() (*Store, error) {
	dir, err := config.ReleasesDir()
	if err != nil {
		return nil, err
	}
	return Open(dir)
}

func Open(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, fmt.Errorf("create releases dir: %w", err)
	}
	return &Store{Root: root}, nil
}

func NewReleaseID(now time.Time, commit string) string {
	ts := now.UTC().Format("20060102-150405")
	short := sanitizeShortCommit(commit)
	var b [2]byte
	_, _ = rand.Read(b[:])
	suffix := hex.EncodeToString(b[:])
	if short != "" {
		return fmt.Sprintf("%s-%s-%s", ts, short, suffix)
	}
	return fmt.Sprintf("%s-%s", ts, suffix)
}

func sanitizeShortCommit(commit string) string {
	commit = strings.ToLower(strings.TrimSpace(commit))
	var b strings.Builder
	for _, r := range commit {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() == 7 {
				break
			}
		}
	}
	return b.String()
}

func ValidateReleaseID(id string) error {
	if !releaseIDPattern.MatchString(id) || strings.Contains(id, "..") {
		return fmt.Errorf("invalid release id %q", id)
	}
	return nil
}

func (s *Store) ReleaseDir(slug, id string) (string, error) {
	if err := config.ValidateSlug(slug); err != nil {
		return "", err
	}
	if err := ValidateReleaseID(id); err != nil {
		return "", err
	}
	return filepath.Join(s.Root, slug, id), nil
}

func (s *Store) IPAPath(slug, id string) (string, error) {
	dir, err := s.ReleaseDir(slug, id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "app.ipa"), nil
}

func (s *Store) SaveRelease(srcIPAPath string, rel Release) (Release, string, error) {
	if err := config.ValidateSlug(rel.App); err != nil {
		return Release{}, "", err
	}
	if rel.CreatedAt.IsZero() {
		rel.CreatedAt = time.Now().UTC()
	}
	if rel.ID == "" {
		rel.ID = NewReleaseID(rel.CreatedAt, rel.Commit)
	}
	if err := ValidateReleaseID(rel.ID); err != nil {
		return Release{}, "", err
	}

	dir, err := s.ReleaseDir(rel.App, rel.ID)
	if err != nil {
		return Release{}, "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Release{}, "", fmt.Errorf("create release dir: %w", err)
	}

	dstIPA := filepath.Join(dir, "app.ipa")
	size, sum, err := copyAndHash(srcIPAPath, dstIPA)
	if err != nil {
		os.RemoveAll(dir)
		return Release{}, "", err
	}
	rel.SizeBytes = size
	rel.SHA256 = sum

	if err := s.WriteMetadata(rel); err != nil {
		os.RemoveAll(dir)
		return Release{}, "", err
	}
	return rel, dstIPA, nil
}

func (s *Store) WriteMetadata(rel Release) error {
	dir, err := s.ReleaseDir(rel.App, rel.ID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(rel, "", "  ")
	if err != nil {
		return fmt.Errorf("encode metadata: %w", err)
	}
	data = append(data, '\n')

	metaPath := filepath.Join(dir, "metadata.json")
	tmp, err := os.CreateTemp(dir, "metadata-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp metadata: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, metaPath); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *Store) GetRelease(slug, id string) (Release, error) {
	dir, err := s.ReleaseDir(slug, id)
	if err != nil {
		return Release{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "metadata.json"))
	if err != nil {
		return Release{}, err
	}
	var rel Release
	if err := json.Unmarshal(data, &rel); err != nil {
		return Release{}, fmt.Errorf("parse metadata %s/%s: %w", slug, id, err)
	}
	return rel, nil
}

func (s *Store) ListReleases(slug string) ([]Release, error) {
	if err := config.ValidateSlug(slug); err != nil {
		return nil, err
	}
	appDir := filepath.Join(s.Root, slug)
	entries, err := os.ReadDir(appDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var releases []Release
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		rel, err := s.GetRelease(slug, entry.Name())
		if err != nil {
			continue
		}
		releases = append(releases, rel)
	}
	sort.Slice(releases, func(i, j int) bool {
		if !releases[i].CreatedAt.Equal(releases[j].CreatedAt) {
			return releases[i].CreatedAt.After(releases[j].CreatedAt)
		}
		return releases[i].ID > releases[j].ID
	})
	return releases, nil
}

func (s *Store) LatestRelease(slug string) (*Release, error) {
	releases, err := s.ListReleases(slug)
	if err != nil {
		return nil, err
	}
	if len(releases) == 0 {
		return nil, os.ErrNotExist
	}
	latest := releases[0]
	return &latest, nil
}

func (s *Store) ListApps() ([]AppSummary, error) {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var apps []AppSummary
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		slug := entry.Name()
		if config.ValidateSlug(slug) != nil {
			continue
		}
		releases, err := s.ListReleases(slug)
		if err != nil || len(releases) == 0 {
			continue
		}
		latest := releases[0]
		name := latest.DisplayName
		if name == "" {
			name = slug
		}
		apps = append(apps, AppSummary{
			Slug:         slug,
			DisplayName:  name,
			BundleID:     latest.BundleID,
			ReleaseCount: len(releases),
			Latest:       &latest,
		})
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].Latest != nil && apps[j].Latest != nil {
			if !apps[i].Latest.CreatedAt.Equal(apps[j].Latest.CreatedAt) {
				return apps[i].Latest.CreatedAt.After(apps[j].Latest.CreatedAt)
			}
		}
		return apps[i].Slug < apps[j].Slug
	})
	return apps, nil
}

func (s *Store) Prune(slug string, keep int) ([]string, error) {
	if keep < 1 {
		return nil, nil
	}
	releases, err := s.ListReleases(slug)
	if err != nil {
		return nil, err
	}
	if len(releases) <= keep {
		return nil, nil
	}
	var removed []string
	for _, rel := range releases[keep:] {
		dir, err := s.ReleaseDir(slug, rel.ID)
		if err != nil {
			continue
		}
		if err := os.RemoveAll(dir); err == nil {
			removed = append(removed, rel.ID)
		}
	}
	return removed, nil
}

func (s *Store) DeleteRelease(slug, id string) error {
	dir, err := s.ReleaseDir(slug, id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func (s *Store) DeleteApp(slug string) error {
	if err := config.ValidateSlug(slug); err != nil {
		return err
	}
	dir := filepath.Join(s.Root, slug)
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func copyAndHash(src, dst string) (int64, string, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, "", fmt.Errorf("open source ipa: %w", err)
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return 0, "", fmt.Errorf("create destination ipa: %w", err)
	}
	defer func() {
		if out != nil {
			out.Close()
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err != nil {
		return 0, "", fmt.Errorf("copy ipa: %w", err)
	}
	if err := out.Close(); err != nil {
		out = nil
		return 0, "", fmt.Errorf("close ipa: %w", err)
	}
	out = nil
	return n, hex.EncodeToString(h.Sum(nil)), nil
}
