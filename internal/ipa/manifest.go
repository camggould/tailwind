package ipa

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
)

type ManifestInput struct {
	IPAURL        string
	BundleID      string
	BundleVersion string
	Title         string
}

func RenderManifest(in ManifestInput) ([]byte, error) {
	if strings.TrimSpace(in.IPAURL) == "" {
		return nil, fmt.Errorf("manifest IPA URL is required")
	}
	if strings.TrimSpace(in.BundleID) == "" {
		return nil, fmt.Errorf("manifest bundle identifier is required")
	}
	version := strings.TrimSpace(in.BundleVersion)
	if version == "" {
		version = "1.0"
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = in.BundleID
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	buf.WriteString(`<plist version="1.0">` + "\n")
	buf.WriteString(`<dict>` + "\n")
	buf.WriteString("  <key>items</key>\n")
	buf.WriteString("  <array>\n")
	buf.WriteString("    <dict>\n")
	buf.WriteString("      <key>assets</key>\n")
	buf.WriteString("      <array>\n")
	buf.WriteString("        <dict>\n")
	buf.WriteString("          <key>kind</key>\n")
	buf.WriteString("          <string>software-package</string>\n")
	buf.WriteString("          <key>url</key>\n")
	buf.WriteString("          <string>")
	if err := xml.EscapeText(&buf, []byte(in.IPAURL)); err != nil {
		return nil, err
	}
	buf.WriteString("</string>\n")
	buf.WriteString("        </dict>\n")
	buf.WriteString("      </array>\n")
	buf.WriteString("      <key>metadata</key>\n")
	buf.WriteString("      <dict>\n")
	buf.WriteString("        <key>bundle-identifier</key>\n")
	buf.WriteString("        <string>")
	if err := xml.EscapeText(&buf, []byte(in.BundleID)); err != nil {
		return nil, err
	}
	buf.WriteString("</string>\n")
	buf.WriteString("        <key>bundle-version</key>\n")
	buf.WriteString("        <string>")
	if err := xml.EscapeText(&buf, []byte(version)); err != nil {
		return nil, err
	}
	buf.WriteString("</string>\n")
	buf.WriteString("        <key>kind</key>\n")
	buf.WriteString("        <string>software</string>\n")
	buf.WriteString("        <key>title</key>\n")
	buf.WriteString("        <string>")
	if err := xml.EscapeText(&buf, []byte(title)); err != nil {
		return nil, err
	}
	buf.WriteString("</string>\n")
	buf.WriteString("      </dict>\n")
	buf.WriteString("    </dict>\n")
	buf.WriteString("  </array>\n")
	buf.WriteString("</dict>\n")
	buf.WriteString("</plist>\n")
	return buf.Bytes(), nil
}

func InstallURL(manifestURL string) string {
	return "itms-services://?action=download-manifest&url=" + url.QueryEscape(manifestURL)
}
