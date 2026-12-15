package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/camggould/tailwind/internal/config"
	"github.com/camggould/tailwind/internal/daemon"
	"github.com/camggould/tailwind/internal/devicectl"
	"github.com/camggould/tailwind/internal/ipa"
	"github.com/camggould/tailwind/internal/push"
	"github.com/camggould/tailwind/internal/store"
	"github.com/camggould/tailwind/internal/tailscale"
)

var Version = "dev"

func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	ctx := context.Background()
	cmd := args[0]
	rest := args[1:]

	var err error
	switch cmd {
	case "init":
		err = runInit(ctx, rest, stdout, stderr)
	case "push":
		err = runPush(ctx, rest, stdout, stderr)
	case "apps", "list":
		err = runApps(rest, stdout)
	case "releases":
		err = runReleases(rest, stdout)
	case "remove", "rm":
		err = runRemove(rest, stdout)
	case "status":
		err = runStatus(ctx, rest, stdout)
	case "devices":
		err = runDevices(ctx, rest, stdout)
	case "daemon":
		err = runDaemon(ctx, rest, stdout, stderr)
	case "serve":
		err = runServe(ctx, rest, stdout)
	case "doctor":
		err = runDoctor(ctx, stdout)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, Version)
		return 0
	case "help", "-h", "--help":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command: %s\n\n", cmd)
		printUsage(stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `tailwind — remote iOS deployment over Tailscale

Usage:
  tailwind init [flags]                     Detect Tailscale host, save config, configure tailscale serve
  tailwind push <App.ipa|.xcarchive> [flags] Publish an IPA (optional LAN silent install + Tailscale OTA)
  tailwind apps [--json]                    List published apps
  tailwind releases <app> [--json]          List releases for an app
  tailwind remove <app> [--release <id>]    Delete an app or a single release
  tailwind status [--app <slug>] [--json]   Show daemon, Tailscale URL, and app status
  tailwind devices [--json]                 List paired physical iOS devices
  tailwind daemon <run|install|uninstall|restart|status|logs>
  tailwind serve <setup|status|off>         Manage Tailscale HTTPS proxy
  tailwind doctor                           Verify Tailscale, daemon, and macOS tools
  tailwind version                          Print version
`)
}

func runInit(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	httpsPort := fs.Int("https-port", 0, "Tailscale HTTPS port (default: auto-select free port starting at 8787)")
	localPort := fs.Int("local-port", 0, "Local HTTP port on 127.0.0.1 (default: 8787)")
	device := fs.String("device", "", "Default paired physical iOS device UDID")
	keep := fs.Int("keep", 0, "Default number of releases to keep per app (default: 10)")
	notifyCmd := fs.String("notify-cmd", "", "Default shell hook command run after push")
	webhookURL := fs.String("webhook-url", "", "Default webhook URL posted after push")
	noServe := fs.Bool("no-serve", false, "Skip configuring tailscale serve")
	asJSON := fs.Bool("json", false, "Output JSON")

	if err := fs.Parse(reorderArgs(args, map[string]bool{"no-serve": true, "json": true})); err != nil {
		return err
	}

	cfg, exists, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	if !exists {
		cfg = config.Default()
	}

	tsStatus, tsErr := tailscale.GetStatus(ctx)
	if tsErr != nil {
		return fmt.Errorf("detect Tailscale MagicDNS host: %w", tsErr)
	}
	if tsStatus.DNSName == "" {
		return fmt.Errorf("Tailscale MagicDNS name is empty; enable MagicDNS and HTTPS in your Tailscale admin console")
	}
	cfg.TailscaleHost = tsStatus.DNSName

	if *localPort > 0 {
		cfg.LocalPort = *localPort
	} else if !exists || (!daemon.HealthCheck(ctx, cfg.LocalPort) && !isLocalPortFree(cfg.LocalPort)) {
		cfg.LocalPort = chooseLocalPort(ctx, cfg.LocalPort)
	}
	if *httpsPort > 0 {
		cfg.HTTPSPort = *httpsPort
	} else {
		entries, _ := tailscale.GetServeEntries(ctx)
		cfg.HTTPSPort = tailscale.ChooseHTTPSPort(entries, cfg.LocalPort, cfg.LocalPort)
	}
	if *keep > 0 {
		cfg.KeepReleases = *keep
	}
	if strings.TrimSpace(*device) != "" {
		cfg.DefaultDevice = strings.TrimSpace(*device)
	} else if cfg.DefaultDevice == "" {
		if devs, err := devicectl.ListPhysicalDevices(ctx, 4); err == nil && len(devs) == 1 {
			cfg.DefaultDevice = devs[0].UDID
		}
	}
	if strings.TrimSpace(*notifyCmd) != "" {
		cfg.NotifyCmd = strings.TrimSpace(*notifyCmd)
	}
	if strings.TrimSpace(*webhookURL) != "" {
		cfg.WebhookURL = strings.TrimSpace(*webhookURL)
	}

	if err := config.Save(cfg); err != nil {
		return err
	}

	serveConfigured := false
	if !*noServe {
		if err := tailscale.SetupServe(ctx, cfg.HTTPSPort, cfg.LocalPort); err != nil {
			return err
		}
		serveConfigured = true
	}

	cfgPath, _ := config.ConfigPath()
	if *asJSON {
		return printJSON(stdout, map[string]any{
			"config_path":      cfgPath,
			"tailscale_host":   cfg.TailscaleHost,
			"https_port":       cfg.HTTPSPort,
			"local_port":       cfg.LocalPort,
			"base_url":         cfg.BaseURL(),
			"default_device":   cfg.DefaultDevice,
			"keep_releases":    cfg.KeepReleases,
			"serve_configured": serveConfigured,
		})
	}

	fmt.Fprintf(stdout, "Config saved:   %s\n", cfgPath)
	fmt.Fprintf(stdout, "Tailscale URL:  %s -> %s\n", cfg.BaseURL(), cfg.LocalURL())
	if cfg.DefaultDevice != "" {
		fmt.Fprintf(stdout, "Default device: %s\n", cfg.DefaultDevice)
	}
	if serveConfigured {
		fmt.Fprintf(stdout, "Tailscale serve configured on HTTPS port %d.\n", cfg.HTTPSPort)
	}
	fmt.Fprintln(stdout, "Next: run `tailwind daemon install` to start the background server, then `tailwind push ./App.ipa`.")
	return nil
}

func runPush(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	fs.SetOutput(stderr)
	appSlug := fs.String("app", "", "App slug (defaults to normalized bundle display name)")
	displayName := fs.String("name", "", "Display name override")
	commit := fs.String("commit", "", "Commit SHA to record with release")
	branch := fs.String("branch", "", "Branch name to record with release")
	notes := fs.String("notes", "", "Release notes or changelog")
	device := fs.String("device", "", "Paired physical iOS device UDID for optional LAN silent install")
	otaOnly := fs.Bool("ota-only", false, "Skip LAN devicectl install and publish OTA only")
	keep := fs.Int("keep", 0, "Keep last N releases for this app")
	exportMethod := fs.String("export-method", "", "Export method when pushing an .xcarchive (default: release-testing)")
	notifyCmd := fs.String("notify-cmd", "", "Shell hook command run after push")
	webhookURL := fs.String("webhook-url", "", "Webhook URL posted after push")
	asJSON := fs.Bool("json", false, "Output machine-readable JSON")

	reordered := reorderArgs(args, map[string]bool{"ota-only": true, "json": true})
	if err := fs.Parse(reordered); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: tailwind push <path/to/App.ipa|.xcarchive> [flags]")
	}

	cfg, _, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}

	res, err := push.Publish(ctx, cfg, st, push.Options{
		ArtifactPath: fs.Arg(0),
		AppSlug:      *appSlug,
		DisplayName:  *displayName,
		Commit:       *commit,
		Branch:       *branch,
		Notes:        *notes,
		DeviceUDID:   *device,
		OTAOnly:      *otaOnly,
		KeepReleases: *keep,
		ExportMethod: *exportMethod,
		NotifyCmd:    *notifyCmd,
		WebhookURL:   *webhookURL,
	}, nil)
	if err != nil {
		return err
	}

	if *asJSON {
		return printJSON(stdout, res)
	}

	fmt.Fprintf(stdout, "Published %s v%s (%s) [%s]\n", res.Release.DisplayName, res.Release.ShortVersion, res.Release.BuildVersion, res.Release.ID)
	fmt.Fprintf(stdout, "Bundle ID:   %s (%s)\n", res.Release.BundleID, res.Release.ProfileType)
	if res.LANStatus != "" {
		fmt.Fprintf(stdout, "LAN install: %s\n", res.LANStatus)
	}
	fmt.Fprintf(stdout, "Safari page: %s\n", res.PageURL)
	fmt.Fprintf(stdout, "Install URL: %s\n", res.InstallURL)
	fmt.Fprintf(stdout, "Manifest:    %s\n", res.ManifestURL)
	for _, w := range res.Warnings {
		fmt.Fprintf(stderr, "warning: %s\n", w)
	}
	return nil
}

func runApps(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("apps", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, _, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	apps, err := st.ListApps()
	if err != nil {
		return err
	}
	if *asJSON {
		if apps == nil {
			apps = []store.AppSummary{}
		}
		return printJSON(stdout, apps)
	}
	if len(apps) == 0 {
		fmt.Fprintln(stdout, "No apps published yet. Run: tailwind push ./App.ipa")
		return nil
	}
	base := strings.TrimRight(cfg.BaseURL(), "/")
	for _, a := range apps {
		fmt.Fprintf(stdout, "%-18s v%-10s (%s)  %2d releases  %s/apps/%s\n",
			a.Slug, a.Latest.ShortVersion, a.Latest.BuildVersion, a.ReleaseCount, base, a.Slug)
	}
	return nil
}

func runReleases(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("releases", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: tailwind releases <app> [--json]")
	}
	slug := fs.Arg(0)
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	releases, err := st.ListReleases(slug)
	if err != nil {
		return err
	}
	if *asJSON {
		if releases == nil {
			releases = []store.Release{}
		}
		return printJSON(stdout, releases)
	}
	if len(releases) == 0 {
		fmt.Fprintf(stdout, "No releases found for %q.\n", slug)
		return nil
	}
	for _, r := range releases {
		commit := "-"
		if r.Commit != "" {
			commit = r.Commit
			if len(commit) > 7 {
				commit = commit[:7]
			}
		}
		fmt.Fprintf(stdout, "%s  v%s (%s)  %-7s  %s  %s\n",
			r.ID, r.ShortVersion, r.BuildVersion, commit, r.ProfileType, r.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	return nil
}

func runRemove(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	releaseID := fs.String("release", "", "Delete only this release ID")
	if err := fs.Parse(reorderArgs(args, nil)); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: tailwind remove <app> [--release <id>]")
	}
	slug := fs.Arg(0)
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	if strings.TrimSpace(*releaseID) != "" {
		if err := st.DeleteRelease(slug, strings.TrimSpace(*releaseID)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Removed release %s/%s\n", slug, *releaseID)
		return nil
	}
	if err := st.DeleteApp(slug); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Removed app %s\n", slug)
	return nil
}

func runStatus(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	appFilter := fs.String("app", "", "Filter to a single app slug")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"json": true})); err != nil {
		return err
	}

	cfg, configured, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	st, err := store.OpenDefault()
	if err != nil {
		return err
	}
	agentStatus, _ := daemon.StatusLaunchAgent(ctx, cfg.LocalPort)
	apps, err := st.ListApps()
	if err != nil {
		return err
	}

	base := strings.TrimRight(cfg.BaseURL(), "/")
	type appEntry struct {
		store.AppSummary
		PageURL     string `json:"page_url"`
		ManifestURL string `json:"manifest_url"`
		IPAURL      string `json:"ipa_url"`
		InstallURL  string `json:"install_url"`
	}
	var filtered []appEntry
	for _, a := range apps {
		if *appFilter != "" && a.Slug != *appFilter {
			continue
		}
		mURL := fmt.Sprintf("%s/apps/%s/releases/%s/manifest.plist", base, a.Slug, a.Latest.ID)
		filtered = append(filtered, appEntry{
			AppSummary:  a,
			PageURL:     fmt.Sprintf("%s/apps/%s", base, a.Slug),
			ManifestURL: mURL,
			IPAURL:      fmt.Sprintf("%s/apps/%s/releases/%s/app.ipa", base, a.Slug, a.Latest.ID),
			InstallURL:  ipa.InstallURL(mURL),
		})
	}
	if *appFilter != "" && len(filtered) == 0 {
		return fmt.Errorf("app %q not found", *appFilter)
	}

	payload := map[string]any{
		"configured":     configured,
		"tailscale_host": cfg.TailscaleHost,
		"base_url":       base,
		"local_url":      cfg.LocalURL(),
		"https_port":     cfg.HTTPSPort,
		"default_device": cfg.DefaultDevice,
		"daemon":         agentStatus,
		"apps":           filtered,
	}
	if *asJSON {
		return printJSON(stdout, payload)
	}

	daemonState := "stopped"
	if agentStatus.Healthy {
		daemonState = "running"
	} else if agentStatus.Loaded {
		daemonState = "loaded (unhealthy)"
	}
	fmt.Fprintf(stdout, "Daemon:         %s (%s)\n", daemonState, cfg.LocalURL())
	fmt.Fprintf(stdout, "Tailscale URL:  %s\n", base)
	if cfg.DefaultDevice != "" {
		fmt.Fprintf(stdout, "Default device: %s\n", cfg.DefaultDevice)
	}
	if len(filtered) == 0 {
		fmt.Fprintln(stdout, "Apps:           none")
		return nil
	}
	fmt.Fprintln(stdout, "\nApps:")
	for _, a := range filtered {
		fmt.Fprintf(stdout, "  %-16s v%s (%s)  %s\n", a.Slug, a.Latest.ShortVersion, a.Latest.BuildVersion, a.PageURL)
	}
	return nil
}

func runDevices(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("devices", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	timeout := fs.Int("timeout", 6, "Discovery timeout in seconds")
	if err := fs.Parse(reorderArgs(args, map[string]bool{"json": true})); err != nil {
		return err
	}
	devices, err := devicectl.ListPhysicalDevices(ctx, *timeout)
	if err != nil {
		return err
	}
	if *asJSON {
		if devices == nil {
			devices = []devicectl.Device{}
		}
		return printJSON(stdout, devices)
	}
	if len(devices) == 0 {
		fmt.Fprintln(stdout, "No paired physical iOS devices found.")
		return nil
	}
	for _, d := range devices {
		fmt.Fprintf(stdout, "%-28s  %-18s  %-12s  %s\n", d.UDID, d.Model, d.State, d.Name)
	}
	return nil
}

func runDaemon(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: tailwind daemon <run|install|uninstall|restart|status|logs>")
	}
	cfg, _, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "run":
		st, err := store.OpenDefault()
		if err != nil {
			return err
		}
		return daemon.Run(ctx, cfg, st)

	case "install":
		fs := flag.NewFlagSet("daemon install", flag.ContinueOnError)
		fs.SetOutput(stderr)
		binPath := fs.String("bin", "", "Path to tailwind binary (defaults to current executable)")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		st, err := daemon.InstallLaunchAgent(ctx, *binPath)
		if err != nil {
			return err
		}
		// Give launchd a moment to start listening before reporting health.
		for i := 0; i < 10 && !st.Healthy; i++ {
			time.Sleep(200 * time.Millisecond)
			st, _ = daemon.StatusLaunchAgent(ctx, cfg.LocalPort)
		}
		fmt.Fprintf(stdout, "LaunchAgent installed: %s\n", st.PlistPath)
		fmt.Fprintf(stdout, "Daemon healthy:        %v (%s)\n", st.Healthy, cfg.LocalURL())
		fmt.Fprintf(stdout, "Logs:                  %s\n", st.StderrLog)
		return nil

	case "uninstall":
		if err := daemon.UninstallLaunchAgent(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "LaunchAgent uninstalled.")
		return nil

	case "restart":
		st, err := daemon.RestartLaunchAgent(ctx, cfg.LocalPort)
		if err != nil {
			return err
		}
		for i := 0; i < 10 && !st.Healthy; i++ {
			time.Sleep(200 * time.Millisecond)
			st, _ = daemon.StatusLaunchAgent(ctx, cfg.LocalPort)
		}
		fmt.Fprintf(stdout, "Daemon restarted (healthy: %v)\n", st.Healthy)
		return nil

	case "status":
		fs := flag.NewFlagSet("daemon status", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "Output JSON")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		st, err := daemon.StatusLaunchAgent(ctx, cfg.LocalPort)
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(stdout, st)
		}
		fmt.Fprintf(stdout, "Label:     %s\n", st.Label)
		fmt.Fprintf(stdout, "Installed: %v (%s)\n", st.Installed, st.PlistPath)
		fmt.Fprintf(stdout, "Loaded:    %v\n", st.Loaded)
		fmt.Fprintf(stdout, "Healthy:   %v (%s)\n", st.Healthy, cfg.LocalURL())
		return nil

	case "logs":
		logsDir, err := config.LogsDir()
		if err != nil {
			return err
		}
		errLog := filepath.Join(logsDir, "daemon.stderr.log")
		outLog := filepath.Join(logsDir, "daemon.stdout.log")
		for _, p := range []string{outLog, errLog} {
			if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
				fmt.Fprintf(stdout, "==> %s <==\n%s\n", p, string(data))
			}
		}
		return nil

	default:
		return fmt.Errorf("unknown daemon subcommand %q (expected run|install|uninstall|restart|status|logs)", sub)
	}
}

func runServe(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: tailwind serve <setup|status|off>")
	}
	cfg, _, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	switch args[0] {
	case "setup":
		if err := tailscale.SetupServe(ctx, cfg.HTTPSPort, cfg.LocalPort); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Tailscale serve active: %s -> %s\n", cfg.BaseURL(), cfg.LocalURL())
		return nil
	case "off":
		if err := tailscale.DisableServe(ctx, cfg.HTTPSPort); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Tailscale serve disabled on HTTPS port %d.\n", cfg.HTTPSPort)
		return nil
	case "status":
		entries, err := tailscale.GetServeEntries(ctx)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			fmt.Fprintln(stdout, "No tailscale serve entries active.")
			return nil
		}
		for _, e := range entries {
			marker := ""
			if e.Port == cfg.HTTPSPort {
				marker = " (tailwind)"
			}
			fmt.Fprintf(stdout, "https :%d %s -> %s%s\n", e.Port, e.Path, e.Proxy, marker)
		}
		return nil
	default:
		return fmt.Errorf("unknown serve subcommand %q (expected setup|status|off)", args[0])
	}
}

func runDoctor(ctx context.Context, stdout io.Writer) error {
	cfg, configured, err := config.LoadOrDefault()
	if err != nil {
		return err
	}
	var failed bool
	check := func(name string, ok bool, detail string) {
		state := "ok"
		if !ok {
			state = "FAIL"
			failed = true
		}
		fmt.Fprintf(stdout, "[%-4s] %-18s %s\n", state, name, detail)
	}

	cfgPath, _ := config.ConfigPath()
	check("config", configured, cfgPath)

	tsStatus, tsErr := tailscale.GetStatus(ctx)
	if tsErr != nil {
		check("tailscale", false, tsErr.Error())
	} else {
		check("tailscale", tsStatus.BackendState == "Running" && tsStatus.DNSName != "",
			fmt.Sprintf("%s (%s)", tsStatus.BackendState, tsStatus.DNSName))
	}

	entries, serveErr := tailscale.GetServeEntries(ctx)
	if serveErr != nil {
		check("tailscale serve", false, serveErr.Error())
	} else {
		expected := fmt.Sprintf("http://127.0.0.1:%d", cfg.LocalPort)
		matched := false
		for _, e := range entries {
			if e.Port == cfg.HTTPSPort && (e.Proxy == expected || e.Proxy == fmt.Sprintf("http://localhost:%d", cfg.LocalPort)) {
				matched = true
				break
			}
		}
		detail := fmt.Sprintf("port %d -> %s", cfg.HTTPSPort, expected)
		if !matched {
			detail = fmt.Sprintf("not configured for port %d (run `tailwind serve setup`)", cfg.HTTPSPort)
		}
		check("tailscale serve", matched, detail)
	}

	healthy := daemon.HealthCheck(ctx, cfg.LocalPort)
	detail := cfg.LocalURL()
	if !healthy {
		detail += " not reachable (run `tailwind daemon install`)"
	}
	check("daemon", healthy, detail)

	_, plutilErr := exec.LookPath("plutil")
	check("plutil", plutilErr == nil, "binary plist inspection")

	_, dittoErr := exec.LookPath("ditto")
	check("ditto", dittoErr == nil, "LAN .app extraction")

	_, xcrunErr := exec.LookPath("xcrun")
	check("xcrun", xcrunErr == nil, "optional LAN devicectl install")

	if failed {
		return errors.New("one or more checks failed")
	}
	return nil
}

func printJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func isLocalPortFree(port int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func chooseLocalPort(ctx context.Context, preferred int) int {
	if preferred <= 0 {
		preferred = config.DefaultLocalPort
	}
	for port := preferred; port < preferred+100; port++ {
		if daemon.HealthCheck(ctx, port) || isLocalPortFree(port) {
			return port
		}
	}
	return preferred
}

// reorderArgs moves flags before positional arguments so Go's flag.FlagSet accepts flags anywhere.
func reorderArgs(args []string, boolFlags map[string]bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if strings.Contains(name, "=") || boolFlags[name] {
				continue
			}
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		positional = append(positional, arg)
	}
	return append(flags, positional...)
}
