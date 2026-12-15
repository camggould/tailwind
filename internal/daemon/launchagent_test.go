package daemon

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
)

func TestRenderLaunchAgentPlist(t *testing.T) {
	data := RenderLaunchAgentPlist("/Users/alice/.local/bin/tailwind", "/tmp/out.log", "/tmp/err.log", "/Users/alice")
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("invalid launchagent xml: %v\n%s", err, string(data))
		}
	}
	s := string(data)
	for _, want := range []string{
		LaunchAgentLabel,
		"/Users/alice/.local/bin/tailwind",
		"<string>daemon</string>",
		"<string>run</string>",
		"<key>KeepAlive</key>",
		"/opt/homebrew/bin",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("launchagent plist missing %q:\n%s", want, s)
		}
	}
}
