package cores

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Сравниваем только новые общие файлы. Контекст изменений в исходных файлах ядер различается.
func TestSharedPatchFiles(t *testing.T) {
	read := func(engine string) map[string]string {
		files := make(map[string]string)
		paths, err := filepath.Glob(filepath.Join("..", "..", "engines-specs", engine, "patches", "*.patch"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, part := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "diff --git ") {
				if !strings.Contains(part, "--- /dev/null\n") {
					continue
				}
				_, body, ok := strings.Cut(part, "+++ b/")
				if !ok {
					continue
				}
				name, body, _ := strings.Cut(body, "\n")
				files[name] = body
			}
		}
		return files
	}
	mrtt, qwdtt := read("mrtt"), read("qwdtt")
	for _, file := range []string{"go_client/bind_iface_linux.go", "go_client/bind_iface_other.go", "go_client/keenloom_buffers.go", "go_client/keenloom_buffers_test.go", "server/keenloom_buffers_test.go", "server/keenloom_route_test.go", "server/snapshot.go", "server/snapshot_test.go"} {
		if mrtt[file] == "" || mrtt[file] != qwdtt[file] {
			t.Errorf("общий файл %s отсутствует или различается", file)
		}
	}
}
