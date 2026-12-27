// Command build-recovery exports just the program using the router's backup format.
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/nikpsov/keenloom/internal/backup"
)

type environment struct{ meta backup.AppMeta }

func (e environment) AppMeta() backup.AppMeta        { return e.meta }
func (environment) InstalledCores() []backup.CoreRef { return nil }
func (environment) CurrentListenPort() int           { return 0 }

func export(w io.Writer, binary string, meta backup.AppMeta) error {
	mgr := backup.NewManager(backup.Options{BinaryPath: binary, Env: environment{meta}})
	_, err := mgr.ExportToWriter(w, []string{backup.SectionBinary}, backup.KindManual, nil)
	return err
}

func main() {
	if len(os.Args) != 6 {
		log.Fatal("usage: build-recovery BIN_DIR OUT_DIR VERSION BRANCH COMMIT")
	}
	for _, arch := range []string{"aarch64-3.10", "mipsel-3.4", "mips-3.4"} {
		meta := backup.AppMeta{Version: os.Args[3], Branch: os.Args[4], Commit: os.Args[5], Arch: arch}
		name := filepath.Join(os.Args[2], "keenloom-recovery-"+arch+".tar.gz")
		f, err := os.Create(name)
		if err != nil {
			log.Fatal(err)
		}
		err = export(f, filepath.Join(os.Args[1], "keenloom-"+arch), meta)
		closeErr := f.Close()
		if err != nil {
			log.Fatal(err)
		}
		if closeErr != nil {
			log.Fatal(closeErr)
		}
		fmt.Println(name)
	}
}
