package extension

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestBuildZipOriginBinding(t *testing.T) {
	raw, err := BuildZip("http://192.168.1.1:7780")
	if err != nil {
		t.Fatalf("BuildZip: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}

	found := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		found[f.Name] = string(data)
	}

	manifestStr, ok := found["keenloom-login/manifest.json"]
	if !ok {
		t.Fatal("manifest.json missing from zip")
	}
	if strings.Contains(manifestStr, "__PANEL_MATCH__") {
		t.Fatal("placeholder __PANEL_MATCH__ not replaced")
	}
	if !strings.Contains(manifestStr, "http://192.168.1.1:7780/*") {
		t.Fatalf("expected bound match pattern in manifest:\n%s", manifestStr)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(manifestStr), &parsed); err != nil {
		t.Fatalf("manifest.json invalid JSON: %v", err)
	}

	cfgStr := found["keenloom-login/config.js"]
	if !strings.Contains(cfgStr, `KEENLOOM_PANEL_ORIGIN = "http://192.168.1.1:7780"`) {
		t.Fatalf("unexpected config.js:\n%s", cfgStr)
	}
}
