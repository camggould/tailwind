package ipa

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
)

const (
	ProfileTypeAdHoc       = "ad-hoc"
	ProfileTypeDevelopment = "development"
	ProfileTypeEnterprise  = "enterprise"
	ProfileTypeAppStore    = "app-store"
	ProfileTypeUnknown     = "unknown"
)

type Metadata struct {
	BundleID           string     `json:"bundle_id"`
	DisplayName        string     `json:"display_name"`
	ShortVersion       string     `json:"short_version"`
	BuildVersion       string     `json:"build_version"`
	MinOSVersion       string     `json:"min_os_version,omitempty"`
	AppDirName         string     `json:"app_dir_name,omitempty"`
	HasMobileProvision bool       `json:"has_mobile_provision"`
	TeamID             string     `json:"team_id,omitempty"`
	TeamName           string     `json:"team_name,omitempty"`
	ProfileName        string     `json:"profile_name,omitempty"`
	ProfileType        string     `json:"profile_type,omitempty"`
	ProfileExpiration  *time.Time `json:"profile_expiration,omitempty"`
	APSEnvironment     string     `json:"aps_environment,omitempty"`
	ProvisionedDevices []string   `json:"provisioned_devices,omitempty"`
}

func Inspect(ipaPath string) (Metadata, error) {
	zr, err := zip.OpenReader(ipaPath)
	if err != nil {
		return Metadata{}, fmt.Errorf("open ipa zip %s: %w", ipaPath, err)
	}
	defer zr.Close()

	var infoFile *zip.File
	var provFile *zip.File
	var appDirName string

	for _, f := range zr.File {
		clean := path.Clean(strings.TrimPrefix(f.Name, "./"))
		parts := strings.Split(clean, "/")
		if len(parts) != 3 || parts[0] != "Payload" || !strings.HasSuffix(parts[1], ".app") {
			continue
		}
		switch parts[2] {
		case "Info.plist":
			if infoFile == nil {
				infoFile = f
				appDirName = parts[1]
			}
		case "embedded.mobileprovision":
			if provFile == nil {
				provFile = f
			}
		}
	}

	if infoFile == nil {
		return Metadata{}, fmt.Errorf("invalid ipa: Payload/*.app/Info.plist not found")
	}

	infoBytes, err := readZipFile(infoFile, 4<<20)
	if err != nil {
		return Metadata{}, fmt.Errorf("read Info.plist: %w", err)
	}
	infoDict, err := parsePlist(infoBytes)
	if err != nil {
		return Metadata{}, fmt.Errorf("parse Info.plist: %w", err)
	}

	meta := Metadata{
		BundleID:     mapString(infoDict, "CFBundleIdentifier"),
		DisplayName:  firstNonEmpty(mapString(infoDict, "CFBundleDisplayName"), mapString(infoDict, "CFBundleName"), strings.TrimSuffix(appDirName, ".app")),
		ShortVersion: mapString(infoDict, "CFBundleShortVersionString"),
		BuildVersion: mapString(infoDict, "CFBundleVersion"),
		MinOSVersion: mapString(infoDict, "MinimumOSVersion"),
		AppDirName:   appDirName,
		ProfileType:  ProfileTypeUnknown,
	}
	if meta.BundleID == "" {
		return Metadata{}, fmt.Errorf("Info.plist is missing CFBundleIdentifier")
	}
	if meta.ShortVersion == "" {
		meta.ShortVersion = meta.BuildVersion
	}

	if provFile != nil {
		provBytes, err := readZipFile(provFile, 4<<20)
		if err != nil {
			return Metadata{}, fmt.Errorf("read embedded.mobileprovision: %w", err)
		}
		if err := ParseMobileProvision(provBytes, &meta); err != nil {
			return Metadata{}, fmt.Errorf("parse embedded.mobileprovision: %w", err)
		}
	}

	return meta, nil
}

// ParseMobileProvision extracts signing & provisioning fields from raw CMS or XML mobileprovision bytes.
func ParseMobileProvision(raw []byte, meta *Metadata) error {
	xmlBytes, err := extractEmbeddedXMLPlist(raw)
	if err != nil {
		return err
	}
	dict, err := parsePlist(xmlBytes)
	if err != nil {
		return err
	}
	meta.HasMobileProvision = true
	meta.ProfileName = mapString(dict, "Name")
	meta.TeamName = mapString(dict, "TeamName")
	if teams := mapStringSlice(dict, "TeamIdentifier"); len(teams) > 0 {
		meta.TeamID = teams[0]
	}
	if expStr := mapString(dict, "ExpirationDate"); expStr != "" {
		if t, err := parsePlistDate(expStr); err == nil {
			meta.ProfileExpiration = &t
		}
	}
	meta.ProvisionedDevices = mapStringSlice(dict, "ProvisionedDevices")

	provisionsAll, _ := mapBool(dict, "ProvisionsAllDevices")
	entitlements := mapDict(dict, "Entitlements")
	getTaskAllow := false
	if entitlements != nil {
		getTaskAllow, _ = mapBool(entitlements, "get-task-allow")
		meta.APSEnvironment = mapString(entitlements, "aps-environment")
	}

	switch {
	case provisionsAll:
		meta.ProfileType = ProfileTypeEnterprise
	case len(meta.ProvisionedDevices) > 0 && getTaskAllow:
		meta.ProfileType = ProfileTypeDevelopment
	case len(meta.ProvisionedDevices) > 0:
		meta.ProfileType = ProfileTypeAdHoc
	default:
		meta.ProfileType = ProfileTypeAppStore
	}
	return nil
}

func (m Metadata) Validate(targetUDID string, now time.Time) []string {
	var warnings []string
	if !m.HasMobileProvision {
		warnings = append(warnings, "IPA has no embedded.mobileprovision; iOS cannot install an unsigned build over-the-air.")
		return warnings
	}
	if m.ProfileType == ProfileTypeAppStore {
		warnings = append(warnings, "Provisioning profile is App Store distribution and cannot be installed over-the-air; export with release-testing (ad-hoc) or development.")
	}
	if m.ProfileExpiration != nil && now.After(*m.ProfileExpiration) {
		warnings = append(warnings, fmt.Sprintf("Provisioning profile expired on %s.", m.ProfileExpiration.UTC().Format("2006-01-02")))
	}
	targetUDID = strings.TrimSpace(targetUDID)
	if targetUDID != "" && m.ProfileType != ProfileTypeEnterprise && m.ProfileType != ProfileTypeAppStore {
		if !m.IncludesDevice(targetUDID) {
			warnings = append(warnings, fmt.Sprintf("Target device %s is not listed in embedded.mobileprovision (%d provisioned devices).", targetUDID, len(m.ProvisionedDevices)))
		}
	}
	return warnings
}

func (m Metadata) IncludesDevice(udid string) bool {
	target := strings.ToLower(strings.TrimSpace(udid))
	if target == "" {
		return false
	}
	for _, d := range m.ProvisionedDevices {
		if strings.ToLower(strings.TrimSpace(d)) == target {
			return true
		}
	}
	return false
}

func extractEmbeddedXMLPlist(raw []byte) ([]byte, error) {
	start := bytes.Index(raw, []byte("<?xml"))
	if start < 0 {
		start = bytes.Index(raw, []byte("<plist"))
	}
	if start < 0 {
		return nil, fmt.Errorf("no XML plist found in mobileprovision")
	}
	endTag := []byte("</plist>")
	end := bytes.Index(raw[start:], endTag)
	if end < 0 {
		return nil, fmt.Errorf("unterminated plist in mobileprovision")
	}
	return raw[start : start+end+len(endTag)], nil
}

func parsePlistDate(s string) (time.Time, error) {
	layouts := []string{
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02 15:04:05 -0700",
		"2006-01-02T15:04:05Z",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported date %q", s)
}

func readZipFile(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, limit))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
