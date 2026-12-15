package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type Status struct {
	BackendState string   `json:"backend_state"`
	HostName     string   `json:"host_name"`
	DNSName      string   `json:"dns_name"`
	TailscaleIPs []string `json:"tailscale_ips,omitempty"`
}

type ServeEntry struct {
	Port  int    `json:"port"`
	Path  string `json:"path"`
	Proxy string `json:"proxy"`
}

func FindBinary() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	candidates := []string{
		"/usr/local/bin/tailscale",
		"/opt/homebrew/bin/tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("tailscale CLI not found in PATH or standard macOS locations")
}

func GetStatus(ctx context.Context) (Status, error) {
	bin, err := FindBinary()
	if err != nil {
		return Status{}, err
	}
	out, err := exec.CommandContext(ctx, bin, "status", "--json").CombinedOutput()
	if err != nil {
		return Status{}, fmt.Errorf("tailscale status failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return ParseStatusJSON(out)
}

func ParseStatusJSON(data []byte) (Status, error) {
	var raw struct {
		BackendState string   `json:"BackendState"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Self         struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
		} `json:"Self"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return Status{}, fmt.Errorf("parse tailscale status: %w", err)
	}
	return Status{
		BackendState: raw.BackendState,
		HostName:     strings.TrimSpace(raw.Self.HostName),
		DNSName:      strings.TrimSuffix(strings.TrimSpace(raw.Self.DNSName), "."),
		TailscaleIPs: raw.TailscaleIPs,
	}, nil
}

func GetServeEntries(ctx context.Context) ([]ServeEntry, error) {
	bin, err := FindBinary()
	if err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, bin, "serve", "status", "--json").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("tailscale serve status failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return ParseServeStatusJSON(out)
}

func ParseServeStatusJSON(data []byte) ([]ServeEntry, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil, nil
	}
	var raw struct {
		Web map[string]struct {
			Handlers map[string]struct {
				Proxy string `json:"Proxy"`
			} `json:"Handlers"`
		} `json:"Web"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse tailscale serve status: %w", err)
	}
	var entries []ServeEntry
	for hostPort, webCfg := range raw.Web {
		port := 443
		if idx := strings.LastIndex(hostPort, ":"); idx >= 0 {
			if p, err := strconv.Atoi(hostPort[idx+1:]); err == nil {
				port = p
			}
		}
		for p, h := range webCfg.Handlers {
			entries = append(entries, ServeEntry{
				Port:  port,
				Path:  p,
				Proxy: h.Proxy,
			})
		}
	}
	return entries, nil
}

func ChooseHTTPSPort(entries []ServeEntry, preferred, localPort int) int {
	if preferred <= 0 {
		preferred = 8787
	}
	expectedProxy := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	used := map[int]string{}
	for _, e := range entries {
		used[e.Port] = e.Proxy
	}
	for port := preferred; port < preferred+100; port++ {
		existing, busy := used[port]
		if !busy || existing == expectedProxy || existing == fmt.Sprintf("http://localhost:%d", localPort) {
			return port
		}
	}
	return preferred
}

func SetupServe(ctx context.Context, httpsPort, localPort int) error {
	bin, err := FindBinary()
	if err != nil {
		return err
	}
	target := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	cmd := exec.CommandContext(ctx, bin, "serve", "--bg", fmt.Sprintf("--https=%d", httpsPort), target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tailscale serve failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func DisableServe(ctx context.Context, httpsPort int) error {
	bin, err := FindBinary()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "serve", fmt.Sprintf("--https=%d", httpsPort), "off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("tailscale serve off failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
