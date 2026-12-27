package updater

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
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
	if !info.UpdateAvailable || info.LatestVersion != "0.2.0" || info.SHA256 != "deadbeef" || info.Branch != "main" {
		t.Fatalf("unexpected UpdateInfo: %+v", info)
	}
}

func TestBranchSlug(t *testing.T) {
	cases := map[string]string{
		"dev":              "dev",
		"feat/ui-refresh":  "feat-ui-refresh",
		"Feature/VK__Test": "feature-vk__test",
		"  fix--a//b  ":    "fix-a-b",
	}
	for in, want := range cases {
		if got := BranchSlug(in); got != want {
			t.Fatalf("BranchSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUpdaterListAndCheckBranch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/nikpsov/keenloom/branches":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"name": "feat/ui", "commit": map[string]string{"sha": "1111111aaaa"}},
				{"name": "main", "commit": map[string]string{"sha": "2222222bbbb"}},
				{"name": "dev", "commit": map[string]string{"sha": "3333333cccc"}},
				{"name": "gh-pages", "commit": map[string]string{"sha": "4444444dddd"}},
			})
		case "/repos/nikpsov/keenloom/releases":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tag_name": "branch-dev", "name": "Branch dev (0.0.9~dev.5)", "published_at": "2026-12-06T15:00:00Z"},
			})
		case "/nikpsov/keenloom/releases/download/branch-dev/branch-manifest.json":
			_ = json.NewEncoder(w).Encode(BranchManifest{
				Branch:  "dev",
				Slug:    "dev",
				Tag:     "branch-dev",
				Version: "0.0.9~dev.5",
				Commit:  "3333333",
				BuiltAt: "2026-12-06T15:00:00Z",
				Packages: map[string]BranchPackage{
					"aarch64-3.10": {
						Filename: "keenloom_0.0.9-dev.5_aarch64-3.10.ipk",
						Size:     3100000,
						SHA256:   "cafebabe",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	upd := NewUpdater("aarch64-3.10", srv.Client()).WithGitHubBases(srv.URL, srv.URL)

	branches, err := upd.ListBranches(context.Background(), "nikpsov/keenloom")
	if err != nil {
		t.Fatalf("ListBranches: %v", err)
	}
	if len(branches) != 3 {
		t.Fatalf("want 3 branches (gh-pages excluded), got %d: %+v", len(branches), branches)
	}
	if branches[0].Name != "main" || branches[1].Name != "dev" || !branches[1].HasBuild || branches[2].HasBuild {
		t.Fatalf("unexpected branch ordering/build flags: %+v", branches)
	}

	info, err := upd.CheckBranch(context.Background(), srv.URL, "nikpsov/keenloom", "dev")
	if err != nil {
		t.Fatalf("CheckBranch: %v", err)
	}
	if want := srv.URL + "/nikpsov/keenloom/releases/download/branch-dev/keenloom_0.0.9-dev.5_aarch64-3.10.ipk"; info.DownloadURL != want {
		t.Fatalf("download URL = %q, want %q", info.DownloadURL, want)
	}
	if info.Branch != "dev" || info.Source != "branch" || info.LatestVersion != "0.0.9~dev.5" || info.SHA256 != "cafebabe" {
		t.Fatalf("unexpected branch UpdateInfo: %+v", info)
	}
}
