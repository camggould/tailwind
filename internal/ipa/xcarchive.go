package ipa

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ExportXCArchive exports a pre-built .xcarchive to a temporary .ipa file.
// Caller is responsible for removing the returned cleanup directory.
func ExportXCArchive(ctx context.Context, archivePath, exportMethod string) (ipaPath string, cleanupDir string, err error) {
	apps, err := filepath.Glob(filepath.Join(archivePath, "Products", "Applications", "*.app"))
	if err != nil || len(apps) == 0 {
		return "", "", fmt.Errorf("no .app bundle found inside %s", archivePath)
	}

	var teamID string
	var detectedMethod string
	provPath := filepath.Join(apps[0], "embedded.mobileprovision")
	if provBytes, readErr := os.ReadFile(provPath); readErr == nil {
		var m Metadata
		if parseErr := ParseMobileProvision(provBytes, &m); parseErr == nil {
			teamID = m.TeamID
			if m.ProfileType == ProfileTypeDevelopment {
				detectedMethod = "development"
			}
		}
	}

	method := strings.TrimSpace(exportMethod)
	if method == "" {
		if detectedMethod != "" {
			method = detectedMethod
		} else {
			method = "release-testing"
		}
	}

	tmpDir, err := os.MkdirTemp("", "tailwind-export-*")
	if err != nil {
		return "", "", fmt.Errorf("create temp export dir: %w", err)
	}

	plistPath := filepath.Join(tmpDir, "ExportOptions.plist")
	outDir := filepath.Join(tmpDir, "out")
	if err := os.WriteFile(plistPath, renderExportOptionsPlist(method, teamID), 0o600); err != nil {
		os.RemoveAll(tmpDir)
		return "", "", err
	}

	cmd := exec.CommandContext(ctx, "xcodebuild",
		"-exportArchive",
		"-archivePath", archivePath,
		"-exportOptionsPlist", plistPath,
		"-exportPath", outDir,
		"-allowProvisioningUpdates",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		os.RemoveAll(tmpDir)
		return "", "", fmt.Errorf("xcodebuild -exportArchive failed: %w\n%s", err, tailLines(string(out), 25))
	}

	ipas, err := filepath.Glob(filepath.Join(outDir, "*.ipa"))
	if err != nil || len(ipas) == 0 {
		os.RemoveAll(tmpDir)
		return "", "", fmt.Errorf("xcodebuild -exportArchive succeeded but produced no .ipa")
	}
	return ipas[0], tmpDir, nil
}

func renderExportOptionsPlist(method, teamID string) []byte {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	buf.WriteString(`<plist version="1.0"><dict>` + "\n")
	buf.WriteString("  <key>method</key><string>")
	_ = xml.EscapeText(&buf, []byte(method))
	buf.WriteString("</string>\n")
	buf.WriteString("  <key>signingStyle</key><string>automatic</string>\n")
	if strings.TrimSpace(teamID) != "" {
		buf.WriteString("  <key>teamID</key><string>")
		_ = xml.EscapeText(&buf, []byte(strings.TrimSpace(teamID)))
		buf.WriteString("</string>\n")
	}
	buf.WriteString("  <key>compileBitcode</key><false/>\n")
	buf.WriteString("  <key>stripSwiftSymbols</key><true/>\n")
	buf.WriteString("  <key>thinning</key><string>&lt;none&gt;</string>\n")
	buf.WriteString("</dict></plist>\n")
	return buf.Bytes()
}

func tailLines(s string, max int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) <= max {
		return strings.TrimSpace(s)
	}
	return strings.Join(lines[len(lines)-max:], "\n")
}
