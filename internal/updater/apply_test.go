package updater

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestSerializedInstall(t *testing.T) {
	if os.Getenv("KEENLOOM_TEST_INSTALL") == "1" {
		time.Sleep(150 * time.Millisecond)
		return
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ipk") }))
	defer srv.Close()
	u := NewUpdater("mips", srv.Client())
	u.tmpDir = t.TempDir()
	var file string
	u.install = func(path string) *exec.Cmd {
		file = path
		cmd := exec.Command(os.Args[0], "-test.run=^TestSerializedInstall$")
		cmd.Env = append(os.Environ(), "KEENLOOM_TEST_INSTALL=1")
		return cmd
	}
	info := UpdateInfo{DownloadURL: srv.URL, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("ipk")))}
	if _, err := u.DownloadAndApply(t.Context(), info); err != nil {
		t.Fatal(err)
	}
	if _, err := u.DownloadAndApply(t.Context(), info); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	u.applyMu.Lock()
	defer u.applyMu.Unlock()
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("package left behind")
	}
}
