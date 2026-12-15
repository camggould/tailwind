package tailscale

import "testing"

func TestParseStatusAndServeAndChoosePort(t *testing.T) {
	statusJSON := `{
	  "BackendState": "Running",
	  "TailscaleIPs": ["100.64.0.1"],
	  "Self": {
	    "HostName": "my-mac",
	    "DNSName": "my-mac.tail1234.ts.net."
	  }
	}`
	st, err := ParseStatusJSON([]byte(statusJSON))
	if err != nil {
		t.Fatalf("ParseStatusJSON failed: %v", err)
	}
	if st.DNSName != "my-mac.tail1234.ts.net" {
		t.Fatalf("expected trimmed DNSName, got %q", st.DNSName)
	}

	serveJSON := `{
	  "Web": {
	    "my-mac.tail1234.ts.net:443": {
	      "Handlers": {"/": {"Proxy": "http://127.0.0.1:3773"}}
	    },
	    "my-mac.tail1234.ts.net:8787": {
	      "Handlers": {"/": {"Proxy": "http://127.0.0.1:9999"}}
	    }
	  }
	}`
	entries, err := ParseServeStatusJSON([]byte(serveJSON))
	if err != nil {
		t.Fatalf("ParseServeStatusJSON failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	// Port 8787 is occupied by another backend (:9999), so ChooseHTTPSPort must pick 8788.
	if got := ChooseHTTPSPort(entries, 8787, 8787); got != 8788 {
		t.Fatalf("expected free port 8788, got %d", got)
	}
	// If the localPort matches the existing proxy target (:9999), reuse 8787.
	if got := ChooseHTTPSPort(entries, 8787, 9999); got != 8787 {
		t.Fatalf("expected reuse of port 8787, got %d", got)
	}
}
