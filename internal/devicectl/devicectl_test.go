package devicectl

import "testing"

func TestParseDevicesJSON_NewAndLegacySchemas(t *testing.T) {
	sample := `{
	  "result": {
	    "devices": [
	      {
	        "identifier": "SIM-UUID",
	        "properties": {
	          "hardware": {"reality": "simulated", "udid": "SIM-UDID", "marketingName": "iPhone 17"},
	          "connection": {"state": "connected"}
	        }
	      },
	      {
	        "identifier": "11111111-2222-3333-4444-555555555555",
	        "properties": {
	          "hardware": {
	            "reality": "physical",
	            "udid": "00008110-0011223344556677",
	            "marketingName": "iPhone 18 Pro",
	            "platform": "iOS"
	          },
	          "connection": {"pairingState": "paired", "state": "connected"},
	          "software": {"osVersionNumber": {"stringValue": "27.0"}},
	          "state": {"name": "My iPhone"}
	        }
	      },
	      {
	        "identifier": "LEGACY-UUID",
	        "hardwareProperties": {
	          "reality": "physical",
	          "udid": "00008100-LEGACY",
	          "marketingName": "iPhone 15",
	          "platform": "iOS"
	        },
	        "deviceProperties": {"name": "Legacy Phone", "osVersionNumber": "18.1"},
	        "connectionProperties": {"pairingState": "paired", "tunnelState": "unavailable"}
	      }
	    ]
	  }
	}`

	devs, err := ParseDevicesJSON([]byte(sample))
	if err != nil {
		t.Fatalf("ParseDevicesJSON failed: %v", err)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 physical devices, got %d: %+v", len(devs), devs)
	}

	d0 := devs[0]
	if d0.UDID != "00008110-0011223344556677" || d0.Name != "My iPhone" || !d0.IsReachable() {
		t.Fatalf("unexpected first device: %+v", d0)
	}
	if !d0.Matches("00008110-0011223344556677") || !d0.Matches("11111111-2222-3333-4444-555555555555") {
		t.Fatalf("expected case-insensitive UDID and Identifier matching")
	}

	d1 := devs[1]
	if d1.UDID != "00008100-LEGACY" || d1.Name != "Legacy Phone" || d1.IsReachable() {
		t.Fatalf("unexpected legacy device: %+v", d1)
	}
}
