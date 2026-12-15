package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	DefaultLocalPort    = 8787
	DefaultHTTPSPort    = 8787
	DefaultKeepReleases = 10
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type AppConfig struct {
	Name         string `json:"name,omitempty"`
	DeviceUDID   string `json:"device_udid,omitempty"`
	KeepReleases int    `json:"keep_releases,omitempty"`
	NotifyCmd    string `json:"notify_cmd,omitempty"`
	WebhookURL   string `json:"webhook_url,omitempty"`
}

type Config struct {
	TailscaleHost string               `json:"tailscale_host"`
	HTTPSPort     int                  `json:"https_port"`
	LocalPort     int                  `json:"local_port"`
	DefaultDevice string               `json:"default_device,omitempty"`
	KeepReleases  int                  `json:"keep_releases"`
	NotifyCmd     string               `json:"notify_cmd,omitempty"`
	WebhookURL    string               `json:"webhook_url,omitempty"`
	Apps          map[string]AppConfig `json:"apps,omitempty"`
}

func Default() Config {
	return Config{
		HTTPSPort:    DefaultHTTPSPort,
		LocalPort:    DefaultLocalPort,
		KeepReleases: DefaultKeepReleases,
		Apps:         map[string]AppConfig{},
	}
}

func ConfigDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("TAILWIND_CONFIG_DIR")); v != "" {
		return v, nil
	}
	if v := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); v != "" {
		return filepath.Join(v, "tailwind"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".config", "tailwind"), nil
}

func DataDir() (string, error) {
	if v := strings.TrimSpace(os.Getenv("TAILWIND_DATA_DIR")); v != "" {
		return v, nil
	}
	if v := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); v != "" {
		return filepath.Join(v, "tailwind"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".local", "share", "tailwind"), nil
}

func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func ReleasesDir() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "releases"), nil
}

func LogsDir() (string, error) {
	dir, err := DataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "logs"), nil
}

func Load() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Config{}, err
	}
	return LoadFrom(path)
}

func LoadFrom(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, err
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

func LoadOrDefault() (Config, bool, error) {
	cfg, err := Load()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Default(), false, nil
		}
		return Config{}, false, err
	}
	return cfg, true, nil
}

func Save(cfg Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return SaveTo(path, cfg)
}

func SaveTo(path string, cfg Config) error {
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

func (c *Config) Normalize() {
	c.TailscaleHost = strings.TrimSuffix(strings.TrimSpace(c.TailscaleHost), ".")
	c.DefaultDevice = strings.TrimSpace(c.DefaultDevice)
	c.NotifyCmd = strings.TrimSpace(c.NotifyCmd)
	c.WebhookURL = strings.TrimSpace(c.WebhookURL)
	if c.LocalPort <= 0 {
		c.LocalPort = DefaultLocalPort
	}
	if c.HTTPSPort <= 0 {
		c.HTTPSPort = DefaultHTTPSPort
	}
	if c.KeepReleases <= 0 {
		c.KeepReleases = DefaultKeepReleases
	}
	if c.Apps == nil {
		c.Apps = map[string]AppConfig{}
	}
}

func (c Config) Validate() error {
	if c.LocalPort < 1 || c.LocalPort > 65535 {
		return fmt.Errorf("invalid local_port: %d", c.LocalPort)
	}
	if c.HTTPSPort < 1 || c.HTTPSPort > 65535 {
		return fmt.Errorf("invalid https_port: %d", c.HTTPSPort)
	}
	if c.KeepReleases < 1 {
		return fmt.Errorf("invalid keep_releases: %d", c.KeepReleases)
	}
	for slug := range c.Apps {
		if err := ValidateSlug(slug); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) BaseURL() string {
	host := strings.TrimSuffix(strings.TrimSpace(c.TailscaleHost), ".")
	if host == "" {
		return fmt.Sprintf("http://127.0.0.1:%d", c.LocalPort)
	}
	if c.HTTPSPort == 443 {
		return "https://" + host
	}
	return fmt.Sprintf("https://%s:%d", host, c.HTTPSPort)
}

func (c Config) LocalURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", c.LocalPort)
}

func (c Config) EffectiveDevice(slug, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if app, ok := c.Apps[slug]; ok && strings.TrimSpace(app.DeviceUDID) != "" {
		return strings.TrimSpace(app.DeviceUDID)
	}
	return strings.TrimSpace(c.DefaultDevice)
}

func (c Config) EffectiveKeep(slug string, override int) int {
	if override > 0 {
		return override
	}
	if app, ok := c.Apps[slug]; ok && app.KeepReleases > 0 {
		return app.KeepReleases
	}
	if c.KeepReleases > 0 {
		return c.KeepReleases
	}
	return DefaultKeepReleases
}

func (c Config) EffectiveNotifyCmd(slug, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if app, ok := c.Apps[slug]; ok && strings.TrimSpace(app.NotifyCmd) != "" {
		return strings.TrimSpace(app.NotifyCmd)
	}
	return strings.TrimSpace(c.NotifyCmd)
}

func (c Config) EffectiveWebhookURL(slug, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if app, ok := c.Apps[slug]; ok && strings.TrimSpace(app.WebhookURL) != "" {
		return strings.TrimSpace(app.WebhookURL)
	}
	return strings.TrimSpace(c.WebhookURL)
}

func ValidateSlug(slug string) error {
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("invalid app slug %q: use lowercase letters, digits, '.', '_', or '-'", slug)
	}
	return nil
}

func NormalizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == '.' || r == ' ':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > 64 {
		out = strings.Trim(out[:64], "-._")
	}
	return out
}
