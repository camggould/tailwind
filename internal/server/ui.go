package server

import (
	"fmt"
	"html/template"
	"strings"
	"time"
)

var templateFuncs = template.FuncMap{
	"formatBytes": formatBytes,
	"shortCommit": shortCommit,
	"formatTime": func(t time.Time) string {
		return t.Local().Format("Jan 2, 3:04 PM")
	},
	"relativeTime": relativeTime,
	"safeURL": func(s string) template.URL {
		return template.URL(s)
	},
}

var (
	indexTmpl = template.Must(template.New("index").Funcs(templateFuncs).Parse(baseCSS + indexHTML))
	appTmpl   = template.Must(template.New("app").Funcs(templateFuncs).Parse(baseCSS + appHTML))
)

const baseCSS = `{{define "style"}}
<style>
  :root {
    color-scheme: light dark;
    --bg: #fafafa;
    --surface: #ffffff;
    --text: #111114;
    --muted: #666670;
    --line: rgba(17, 17, 20, 0.09);
    --accent: #0071e3;
    --accent-hover: #0077ed;
    --accent-text: #ffffff;
    --warn-bg: rgba(217, 119, 6, 0.1);
    --warn-text: #92400e;
    --radius: 14px;
  }
  @media (prefers-color-scheme: dark) {
    :root {
      --bg: #0c0c0e;
      --surface: #16161a;
      --text: #f5f5f7;
      --muted: #9898a3;
      --line: rgba(255, 255, 255, 0.09);
      --accent: #0a84ff;
      --accent-hover: #2997ff;
      --accent-text: #ffffff;
      --warn-bg: rgba(245, 158, 11, 0.14);
      --warn-text: #fcd34d;
    }
  }
  * { box-sizing: border-box; }
  html, body {
    margin: 0;
    padding: 0;
    background: var(--bg);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "SF Pro Display", system-ui, sans-serif;
    -webkit-font-smoothing: antialiased;
    line-height: 1.45;
  }
  main {
    max-width: 540px;
    margin: 0 auto;
    padding: 28px 20px 64px;
  }
  header {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 28px;
  }
  .brand {
    font-size: 14px;
    font-weight: 600;
    letter-spacing: -0.01em;
    color: var(--muted);
    text-decoration: none;
  }
  .host {
    font-size: 12px;
    color: var(--muted);
    font-family: ui-monospace, "SF Mono", Menlo, monospace;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  h1 {
    margin: 0 0 6px;
    font-size: 30px;
    font-weight: 700;
    letter-spacing: -0.03em;
    line-height: 1.15;
  }
  .sub {
    margin: 0 0 24px;
    font-size: 14px;
    color: var(--muted);
    word-break: break-word;
  }
  .cta {
    display: block;
    width: 100%;
    padding: 15px 20px;
    border-radius: var(--radius);
    background: var(--accent);
    color: var(--accent-text);
    text-align: center;
    text-decoration: none;
    font-size: 17px;
    font-weight: 600;
    letter-spacing: -0.01em;
    transition: background 0.15s ease, transform 0.08s ease;
  }
  .cta:hover { background: var(--accent-hover); }
  .cta:active { transform: scale(0.99); }
  .meta-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px 16px;
    margin-top: 24px;
    padding-top: 20px;
    border-top: 1px solid var(--line);
  }
  .meta-label {
    font-size: 12px;
    color: var(--muted);
    margin-bottom: 2px;
  }
  .meta-value {
    font-size: 14px;
    font-weight: 500;
    word-break: break-word;
  }
  .mono {
    font-family: ui-monospace, "SF Mono", Menlo, monospace;
    font-size: 13px;
  }
  .notes {
    margin-top: 20px;
    padding: 14px 16px;
    background: var(--surface);
    border-radius: var(--radius);
    font-size: 14px;
    white-space: pre-wrap;
  }
  .warn {
    margin-top: 16px;
    padding: 12px 14px;
    background: var(--warn-bg);
    color: var(--warn-text);
    border-radius: 12px;
    font-size: 13px;
  }
  .warn p { margin: 0 0 6px; }
  .warn p:last-child { margin-bottom: 0; }
  section {
    margin-top: 36px;
  }
  h2 {
    margin: 0 0 12px;
    font-size: 13px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--muted);
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 14px 16px;
    background: var(--surface);
    border-radius: var(--radius);
    text-decoration: none;
    color: inherit;
  }
  .row-title {
    font-size: 15px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .row-sub {
    font-size: 13px;
    color: var(--muted);
    margin-top: 2px;
  }
  .pill {
    flex-shrink: 0;
    padding: 8px 14px;
    border-radius: 999px;
    background: var(--bg);
    color: var(--accent);
    text-decoration: none;
    font-size: 14px;
    font-weight: 600;
  }
  .pill-primary {
    background: var(--accent);
    color: var(--accent-text);
  }
  .empty {
    padding: 24px 0;
    color: var(--muted);
    font-size: 15px;
  }
  pre {
    margin: 14px 0 0;
    padding: 14px 16px;
    background: var(--surface);
    border-radius: var(--radius);
    overflow-x: auto;
    font-family: ui-monospace, "SF Mono", Menlo, monospace;
    font-size: 13px;
    color: var(--text);
  }
  .links {
    margin-top: 14px;
    display: flex;
    gap: 16px;
    font-size: 13px;
  }
  .links a {
    color: var(--muted);
    text-decoration: none;
  }
  .links a:hover { color: var(--text); }
</style>
{{end}}`

const indexHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
  <title>Tailwind</title>
  {{template "style" .}}
</head>
<body>
  <main>
    <header>
      <a class="brand" href="/">Tailwind</a>
      {{if .Host}}<span class="host">{{.Host}}</span>{{end}}
    </header>
    <h1>Apps</h1>
    {{if .Apps}}
      <div class="list" style="margin-top: 20px;">
        {{range .Apps}}
          <div class="row">
            <a href="/apps/{{.Slug}}" style="text-decoration:none;color:inherit;flex:1;min-width:0;">
              <div class="row-title">{{.DisplayName}}</div>
              <div class="row-sub">
                v{{.Latest.ShortVersion}} ({{.Latest.BuildVersion}}){{if .Latest.Commit}} · <span class="mono">{{shortCommit .Latest.Commit}}</span>{{end}} · {{relativeTime .Latest.CreatedAt}}
              </div>
            </a>
            <a class="pill pill-primary" href="{{safeURL .InstallURL}}">Install</a>
          </div>
        {{end}}
      </div>
    {{else}}
      <div class="empty">
        No releases published yet. Push an IPA from your Mac:
        <pre>tailwind push ./App.ipa</pre>
      </div>
    {{end}}
  </main>
</body>
</html>
`

const appHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
  <title>{{.DisplayName}} — Tailwind</title>
  {{template "style" .}}
</head>
<body>
  <main>
    <header>
      <a class="brand" href="/">← Tailwind</a>
      {{if .Host}}<span class="host">{{.Host}}</span>{{end}}
    </header>

    <h1>{{.DisplayName}}</h1>
    <p class="sub">v{{.Latest.ShortVersion}} ({{.Latest.BuildVersion}}) · <span class="mono">{{.Latest.BundleID}}</span></p>

    <a class="cta" href="{{safeURL .InstallURL}}">Install v{{.Latest.ShortVersion}} ({{.Latest.BuildVersion}})</a>

    <div class="links">
      <a href="{{.IPAURL}}">Download IPA ({{formatBytes .Latest.SizeBytes}})</a>
      <a href="{{.ManifestURL}}">manifest.plist</a>
    </div>

    {{if .Latest.Warnings}}
      <div class="warn">
        {{range .Latest.Warnings}}<p>{{.}}</p>{{end}}
      </div>
    {{end}}

    {{if .Latest.Notes}}
      <div class="notes">{{.Latest.Notes}}</div>
    {{end}}

    <div class="meta-grid">
      <div>
        <div class="meta-label">Published</div>
        <div class="meta-value">{{formatTime .Latest.CreatedAt}}</div>
      </div>
      {{if .Latest.Commit}}
      <div>
        <div class="meta-label">Commit</div>
        <div class="meta-value mono">{{shortCommit .Latest.Commit}}{{if .Latest.Branch}} ({{.Latest.Branch}}){{end}}</div>
      </div>
      {{else if .Latest.Branch}}
      <div>
        <div class="meta-label">Branch</div>
        <div class="meta-value mono">{{.Latest.Branch}}</div>
      </div>
      {{end}}
      <div>
        <div class="meta-label">Signing</div>
        <div class="meta-value">{{if .Latest.ProfileType}}{{.Latest.ProfileType}}{{else}}unknown{{end}}{{if .Latest.TeamID}} · <span class="mono">{{.Latest.TeamID}}</span>{{end}}</div>
      </div>
      <div>
        <div class="meta-label">Size</div>
        <div class="meta-value">{{formatBytes .Latest.SizeBytes}}</div>
      </div>
    </div>

    {{if .Older}}
      <section>
        <h2>Previous Releases</h2>
        <div class="list">
          {{range .Older}}
            <div class="row">
              <div style="min-width:0;">
                <div class="row-title">v{{.Release.ShortVersion}} ({{.Release.BuildVersion}}){{if .Release.Commit}} · <span class="mono">{{shortCommit .Release.Commit}}</span>{{end}}</div>
                <div class="row-sub">{{formatTime .Release.CreatedAt}} · {{formatBytes .Release.SizeBytes}}{{if .Release.Notes}} · {{.Release.Notes}}{{end}}</div>
              </div>
              <a class="pill" href="{{safeURL .InstallURL}}">Install</a>
            </div>
          {{end}}
        </div>
      </section>
    {{end}}
  </main>
</body>
</html>
`

func shortCommit(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func relativeTime(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
