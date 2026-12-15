package daemon

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/camggould/tailwind/internal/config"
)

const LaunchAgentLabel = "io.tailwind.daemon"

type AgentStatus struct {
	Label      string `json:"label"`
	PlistPath  string `json:"plist_path"`
	Installed  bool   `json:"installed"`
	Loaded     bool   `json:"loaded"`
	Healthy    bool   `json:"healthy"`
	StdoutLog  string `json:"stdout_log"`
	StderrLog  string `json:"stderr_log"`
	BinaryPath string `json:"binary_path,omitempty"`
}

func LaunchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", LaunchAgentLabel+".plist"), nil
}

func RenderLaunchAgentPlist(binaryPath, stdoutLog, stderrLog, homeDir string) []byte {
	pathEnv := fmt.Sprintf("%s/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", homeDir)
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	buf.WriteString(`<plist version="1.0">` + "\n")
	buf.WriteString(`<dict>` + "\n")
	writeKeyString(&buf, "Label", LaunchAgentLabel)
	buf.WriteString("  <key>ProgramArguments</key>\n  <array>\n")
	writeArrayString(&buf, binaryPath)
	writeArrayString(&buf, "daemon")
	writeArrayString(&buf, "run")
	buf.WriteString("  </array>\n")
	buf.WriteString("  <key>EnvironmentVariables</key>\n  <dict>\n")
	buf.WriteString("    <key>PATH</key>\n    <string>")
	_ = xml.EscapeText(&buf, []byte(pathEnv))
	buf.WriteString("</string>\n  </dict>\n")
	buf.WriteString("  <key>RunAtLoad</key>\n  <true/>\n")
	buf.WriteString("  <key>KeepAlive</key>\n  <true/>\n")
	writeKeyString(&buf, "StandardOutPath", stdoutLog)
	writeKeyString(&buf, "StandardErrorPath", stderrLog)
	buf.WriteString("</dict>\n</plist>\n")
	return buf.Bytes()
}

func InstallLaunchAgent(ctx context.Context, binaryPath string) (AgentStatus, error) {
	if strings.TrimSpace(binaryPath) == "" {
		exe, err := os.Executable()
		if err != nil {
			return AgentStatus{}, fmt.Errorf("resolve executable path: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		binaryPath = exe
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return AgentStatus{}, err
	}
	plistPath, err := LaunchAgentPath()
	if err != nil {
		return AgentStatus{}, err
	}
	logsDir, err := config.LogsDir()
	if err != nil {
		return AgentStatus{}, err
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return AgentStatus{}, fmt.Errorf("create LaunchAgents dir: %w", err)
	}
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return AgentStatus{}, fmt.Errorf("create logs dir: %w", err)
	}

	stdoutLog := filepath.Join(logsDir, "daemon.stdout.log")
	stderrLog := filepath.Join(logsDir, "daemon.stderr.log")
	plist := RenderLaunchAgentPlist(binaryPath, stdoutLog, stderrLog, home)
	if err := os.WriteFile(plistPath, plist, 0o644); err != nil {
		return AgentStatus{}, fmt.Errorf("write launch agent plist: %w", err)
	}

	domain := guiDomain()
	service := domain + "/" + LaunchAgentLabel
	_ = exec.CommandContext(ctx, "launchctl", "bootout", service).Run()

	out, err := exec.CommandContext(ctx, "launchctl", "bootstrap", domain, plistPath).CombinedOutput()
	if err != nil {
		return AgentStatus{}, fmt.Errorf("launchctl bootstrap failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	_ = exec.CommandContext(ctx, "launchctl", "kickstart", "-k", service).Run()

	cfg, _, _ := config.LoadOrDefault()
	return StatusLaunchAgent(ctx, cfg.LocalPort)
}

func UninstallLaunchAgent(ctx context.Context) error {
	plistPath, err := LaunchAgentPath()
	if err != nil {
		return err
	}
	service := guiDomain() + "/" + LaunchAgentLabel
	_ = exec.CommandContext(ctx, "launchctl", "bootout", service).Run()
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func RestartLaunchAgent(ctx context.Context, localPort int) (AgentStatus, error) {
	service := guiDomain() + "/" + LaunchAgentLabel
	out, err := exec.CommandContext(ctx, "launchctl", "kickstart", "-k", service).CombinedOutput()
	if err != nil {
		return AgentStatus{}, fmt.Errorf("launchctl kickstart failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return StatusLaunchAgent(ctx, localPort)
}

func StatusLaunchAgent(ctx context.Context, localPort int) (AgentStatus, error) {
	plistPath, err := LaunchAgentPath()
	if err != nil {
		return AgentStatus{}, err
	}
	logsDir, err := config.LogsDir()
	if err != nil {
		return AgentStatus{}, err
	}
	st := AgentStatus{
		Label:     LaunchAgentLabel,
		PlistPath: plistPath,
		StdoutLog: filepath.Join(logsDir, "daemon.stdout.log"),
		StderrLog: filepath.Join(logsDir, "daemon.stderr.log"),
	}
	if _, err := os.Stat(plistPath); err == nil {
		st.Installed = true
	}
	service := guiDomain() + "/" + LaunchAgentLabel
	if err := exec.CommandContext(ctx, "launchctl", "print", service).Run(); err == nil {
		st.Loaded = true
	}
	st.Healthy = HealthCheck(ctx, localPort)
	return st, nil
}

func guiDomain() string {
	return fmt.Sprintf("gui/%d", os.Getuid())
}

func writeKeyString(buf *bytes.Buffer, key, value string) {
	buf.WriteString("  <key>")
	_ = xml.EscapeText(buf, []byte(key))
	buf.WriteString("</key>\n  <string>")
	_ = xml.EscapeText(buf, []byte(value))
	buf.WriteString("</string>\n")
}

func writeArrayString(buf *bytes.Buffer, value string) {
	buf.WriteString("    <string>")
	_ = xml.EscapeText(buf, []byte(value))
	buf.WriteString("</string>\n")
}
