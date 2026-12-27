package config

import (
	"path/filepath"
	"testing"
)

func TestSettingsStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	st, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("NewSettingsStore: %v", err)
	}
	got := st.Get()
	if got.ListenPort != DefaultListenPort {
		t.Fatalf("expected default port %d, got %d", DefaultListenPort, got.ListenPort)
	}

	if _, err := st.Update(func(s *Settings) { s.ListenPort = 80 }); err == nil {
		t.Fatalf("expected validation error for privileged port 80")
	}

	updated, err := st.Update(func(s *Settings) {
		s.ListenPort = 2299
		s.FeedURL = "http://mirror.local/keenloom/"
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.ListenPort != 2299 || updated.FeedURL != "http://mirror.local/keenloom" {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}

	reloaded, err := NewSettingsStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.Get() != updated {
		t.Fatalf("reloaded mismatch: got %+v want %+v", reloaded.Get(), updated)
	}
}

func TestEffectiveCoresManifestURL(t *testing.T) {
	def := DefaultSettings()

	t.Run("main release uses default", func(t *testing.T) {
		p, fb, tag := def.EffectiveCoresManifestURL("main", "0.0.19")
		if p != DefaultCoresManifestURL || fb != "" || tag != "" {
			t.Fatalf("got (%q, %q, %q), want default only", p, fb, tag)
		}
	})

	t.Run("local dev build without commit count stays on default", func(t *testing.T) {
		p, fb, tag := def.EffectiveCoresManifestURL("", "0.1.0-dev")
		if p != DefaultCoresManifestURL || fb != "" || tag != "" {
			t.Fatalf("got (%q, %q, %q), want default", p, fb, tag)
		}
	})

	t.Run("dev branch build auto-selects branch-dev with fallback", func(t *testing.T) {
		p, fb, tag := def.EffectiveCoresManifestURL("dev", "0.0.19-dev.7")
		want := "https://github.com/nikpsov/keenloom/releases/download/branch-dev/cores-manifest.json"
		if p != want || fb != DefaultCoresManifestURL || tag != "branch-dev" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", p, fb, tag, want, DefaultCoresManifestURL, "branch-dev")
		}
	})

	t.Run("feature branch with slash slugifies cleanly", func(t *testing.T) {
		p, fb, tag := def.EffectiveCoresManifestURL("feat/WG_Test", "0.0.19-feat-wg_test.2")
		want := "https://github.com/nikpsov/keenloom/releases/download/branch-feat-wg_test/cores-manifest.json"
		if p != want || fb != DefaultCoresManifestURL || tag != "branch-feat-wg_test" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", p, fb, tag, want, DefaultCoresManifestURL, "branch-feat-wg_test")
		}
	})

	t.Run("pre-release version fallback when buildBranch empty", func(t *testing.T) {
		p, fb, tag := def.EffectiveCoresManifestURL("", "0.0.19-dev.6")
		want := "https://github.com/nikpsov/keenloom/releases/download/branch-dev/cores-manifest.json"
		if p != want || fb != DefaultCoresManifestURL || tag != "branch-dev" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", p, fb, tag, want, DefaultCoresManifestURL, "branch-dev")
		}
	})

	t.Run("custom manifest url overrides auto branch", func(t *testing.T) {
		custom := def
		custom.CoresManifestURL = "https://mirror.example/cores-manifest.json"
		p, fb, tag := custom.EffectiveCoresManifestURL("dev", "0.0.19-dev.7")
		if p != custom.CoresManifestURL || fb != "" || tag != "" {
			t.Fatalf("got (%q, %q, %q), want custom only", p, fb, tag)
		}
	})

	t.Run("custom github repo is honored", func(t *testing.T) {
		fork := def
		fork.GitHubRepo = "alice/keenloom-fork"
		p, fb, tag := fork.EffectiveCoresManifestURL("dev", "0.0.19-dev.1")
		want := "https://github.com/alice/keenloom-fork/releases/download/branch-dev/cores-manifest.json"
		if p != want || fb != DefaultCoresManifestURL || tag != "branch-dev" {
			t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", p, fb, tag, want, DefaultCoresManifestURL, "branch-dev")
		}
	})
}

func TestKeenDNSCloudSettingsValidation(t *testing.T) {
	base := DefaultSettings()

	s := base
	s.KeenDNSCloudEnabled = true
	if err := s.Validate(); err == nil {
		t.Fatal("expected error when enabled with empty target")
	}

	s.KeenDNSCloudTarget = "exit:client-1"
	if err := s.Validate(); err != nil {
		t.Fatalf("unexpected error for exit target: %v", err)
	}

	s.KeenDNSCloudTarget = "iface:opkgtun5"
	if err := s.Validate(); err != nil {
		t.Fatalf("unexpected error for iface target: %v", err)
	}

	s.KeenDNSCloudTarget = "iface:bad;rm -rf /"
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for shell-injection iface name")
	}

	s.KeenDNSCloudTarget = "proxy:socks5://127.0.0.1:1080"
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for proxy target")
	}
}

func TestUpdateModeCompatibilityAndValidation(t *testing.T) {
	base := DefaultSettings()

	if got := base.EffectiveUpdateMode(); got != "off" {
		t.Fatalf("default EffectiveUpdateMode = %q, want off", got)
	}

	// Legacy config: updateConnection without updateMode.
	legacyAlways := base
	legacyAlways.UpdateConnection = "iface:Wireguard0"
	if got := legacyAlways.EffectiveUpdateMode(); got != "always" {
		t.Fatalf("legacy always EffectiveUpdateMode = %q, want always", got)
	}

	legacyAuto := base
	legacyAuto.UpdateConnection = "iface:Wireguard0"
	legacyAuto.UpdateFallbackOnly = true
	if got := legacyAuto.EffectiveUpdateMode(); got != "auto" {
		t.Fatalf("legacy auto EffectiveUpdateMode = %q, want auto", got)
	}

	// Explicit mode=off preserves saved updateConnection and passes validation.
	offWithSaved := base
	offWithSaved.UpdateMode = "off"
	offWithSaved.UpdateConnection = "iface:Wireguard0"
	if err := offWithSaved.Validate(); err != nil {
		t.Fatalf("unexpected error for mode=off with saved connection: %v", err)
	}

	// Explicit mode=auto without connection fails validation.
	autoNoConn := base
	autoNoConn.UpdateMode = "auto"
	if err := autoNoConn.Validate(); err == nil {
		t.Fatal("expected error when updateMode=auto with empty connection")
	}

	// Invalid updateMode fails validation.
	badMode := base
	badMode.UpdateMode = "bogus"
	if err := badMode.Validate(); err == nil {
		t.Fatal("expected error for invalid updateMode")
	}
}

func TestBranchVersionFormats(t *testing.T) {
	for version, want := range map[string]string{"0.2.8~dev.20": "dev", "0.2.8-dev.19": "dev", "v0.2.8~test-ui.1": "test-ui", "0.2.8": "", "0.2.8~dev": ""} {
		if got := inferPreReleaseBranchSlug(version); got != want {
			t.Errorf("%s: %q, want %q", version, got, want)
		}
	}
}
