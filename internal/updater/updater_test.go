package updater

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUpdaterParsePackagesGz(t *testing.T) {
	stanza := "Package: keenloom\nVersion: 0.2.0\nArchitecture: aarch64-3.10\nFilename: keenloom_0.2.0_aarch64-3.10.ipk\nSize: 2950000\nSHA256sum: deadbeef\n\n"
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write([]byte(stanza))
	_ = gz.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/aarch64-3.10/Packages.gz" {
			_, _ = w.Write(gzBuf.Bytes())
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	upd := NewUpdater("aarch64-3.10", srv.Client())
	info, err := upd.Check(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.UpdateAvailable || info.LatestVersion != "0.2.0" || info.SHA256 != "deadbeef" {
		t.Fatalf("unexpected UpdateInfo: %+v", info)
	}
}
