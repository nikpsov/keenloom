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
		s.UpdateViaExit = "mrtt-c1"
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.ListenPort != 2299 || updated.FeedURL != "http://mirror.local/keenloom" || updated.UpdateViaExit != "mrtt-c1" {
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
