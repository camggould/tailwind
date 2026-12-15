package devicectl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type Device struct {
	Identifier   string `json:"identifier"`
	UDID         string `json:"udid"`
	Name         string `json:"name"`
	Model        string `json:"model"`
	Platform     string `json:"platform"`
	OSVersion    string `json:"os_version,omitempty"`
	Reality      string `json:"reality"`
	PairingState string `json:"pairing_state"`
	State        string `json:"state"`
}

func (d Device) IsReachable() bool {
	s := strings.ToLower(strings.TrimSpace(d.State))
	return s == "connected" || s == "available"
}

func (d Device) Matches(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	return strings.ToLower(d.UDID) == q || strings.ToLower(d.Identifier) == q
}

func ListPhysicalDevices(ctx context.Context, timeoutSeconds int) ([]Device, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 6
	}
	tmp, err := os.CreateTemp("", "tailwind-devicectl-*.json")
	if err != nil {
		return nil, fmt.Errorf("create temp devicectl file: %w", err)
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath)

	cmd := exec.CommandContext(ctx, "xcrun", "devicectl", "list", "devices",
		"--timeout", fmt.Sprintf("%d", timeoutSeconds),
		"--json-output", tmpPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("devicectl list devices failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("read devicectl output: %w", err)
	}
	return ParseDevicesJSON(data)
}

func ParseDevicesJSON(data []byte) ([]Device, error) {
	var envelope struct {
		Result struct {
			Devices []rawDevice `json:"devices"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("parse devicectl json: %w", err)
	}
	var out []Device
	for _, rd := range envelope.Result.Devices {
		dev := rd.toDevice()
		if !strings.EqualFold(dev.Reality, "physical") {
			continue
		}
		out = append(out, dev)
	}
	return out, nil
}

type rawDevice struct {
	Identifier string `json:"identifier"`
	Properties *struct {
		Connection struct {
			PairingState string `json:"pairingState"`
			State        string `json:"state"`
		} `json:"connection"`
		Hardware struct {
			MarketingName string `json:"marketingName"`
			ProductType   string `json:"productType"`
			Platform      string `json:"platform"`
			Reality       string `json:"reality"`
			UDID          string `json:"udid"`
		} `json:"hardware"`
		Software struct {
			OSVersionNumber struct {
				StringValue string `json:"stringValue"`
			} `json:"osVersionNumber"`
		} `json:"software"`
		State struct {
			Name string `json:"name"`
		} `json:"state"`
	} `json:"properties"`
	ConnectionProperties *struct {
		PairingState string `json:"pairingState"`
		TunnelState  string `json:"tunnelState"`
	} `json:"connectionProperties"`
	DeviceProperties *struct {
		Name            string `json:"name"`
		OSVersionNumber string `json:"osVersionNumber"`
	} `json:"deviceProperties"`
	HardwareProperties *struct {
		MarketingName string `json:"marketingName"`
		ProductType   string `json:"productType"`
		Platform      string `json:"platform"`
		Reality       string `json:"reality"`
		UDID          string `json:"udid"`
	} `json:"hardwareProperties"`
}

func (r rawDevice) toDevice() Device {
	d := Device{Identifier: r.Identifier}
	if r.Properties != nil {
		d.UDID = r.Properties.Hardware.UDID
		d.Reality = r.Properties.Hardware.Reality
		d.Platform = r.Properties.Hardware.Platform
		d.Model = firstNonEmpty(r.Properties.Hardware.MarketingName, r.Properties.Hardware.ProductType)
		d.Name = r.Properties.State.Name
		d.OSVersion = r.Properties.Software.OSVersionNumber.StringValue
		d.PairingState = r.Properties.Connection.PairingState
		d.State = r.Properties.Connection.State
	}
	if r.HardwareProperties != nil {
		d.UDID = firstNonEmpty(d.UDID, r.HardwareProperties.UDID)
		d.Reality = firstNonEmpty(d.Reality, r.HardwareProperties.Reality)
		d.Platform = firstNonEmpty(d.Platform, r.HardwareProperties.Platform)
		d.Model = firstNonEmpty(d.Model, r.HardwareProperties.MarketingName, r.HardwareProperties.ProductType)
	}
	if r.DeviceProperties != nil {
		d.Name = firstNonEmpty(d.Name, r.DeviceProperties.Name)
		d.OSVersion = firstNonEmpty(d.OSVersion, r.DeviceProperties.OSVersionNumber)
	}
	if r.ConnectionProperties != nil {
		d.PairingState = firstNonEmpty(d.PairingState, r.ConnectionProperties.PairingState)
		d.State = firstNonEmpty(d.State, r.ConnectionProperties.TunnelState)
	}
	return d
}

// TryInstallIPA wakes the CoreDevice tunnel, checks if the target device is reachable on LAN/USB,
// and installs the extracted .app bundle silently.
func TryInstallIPA(ctx context.Context, deviceQuery, ipaPath string) (installed bool, status string, err error) {
	devices, err := ListPhysicalDevices(ctx, 6)
	if err != nil {
		return false, "devicectl unavailable", err
	}

	var matched *Device
	for i := range devices {
		if devices[i].Matches(deviceQuery) {
			matched = &devices[i]
			break
		}
	}
	if matched == nil {
		return false, fmt.Sprintf("device %s not paired on this Mac; ready via Tailscale OTA", deviceQuery), nil
	}
	if !matched.IsReachable() {
		return false, fmt.Sprintf("device %s is %s on LAN; ready via Tailscale OTA", deviceQuery, firstNonEmpty(matched.State, "unavailable")), nil
	}

	tmpDir, err := os.MkdirTemp("", "tailwind-lan-install-*")
	if err != nil {
		return false, "extract failed", err
	}
	defer os.RemoveAll(tmpDir)

	extractCmd := exec.CommandContext(ctx, "ditto", "-x", "-k", ipaPath, tmpDir)
	if out, err := extractCmd.CombinedOutput(); err != nil {
		return false, "extract failed", fmt.Errorf("extract ipa for LAN install: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	apps, err := filepath.Glob(filepath.Join(tmpDir, "Payload", "*.app"))
	if err != nil || len(apps) == 0 {
		return false, "extract failed", fmt.Errorf("no Payload/*.app found in %s", ipaPath)
	}

	target := firstNonEmpty(matched.UDID, matched.Identifier)
	installCmd := exec.CommandContext(ctx, "xcrun", "devicectl", "device", "install", "app",
		"--device", target,
		apps[0],
	)
	if out, err := installCmd.CombinedOutput(); err != nil {
		return false, "devicectl install failed", fmt.Errorf("devicectl install failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, fmt.Sprintf("installed on %s (%s)", firstNonEmpty(matched.Name, matched.Model, target), matched.State), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
