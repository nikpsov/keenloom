package cores

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type RoleStatus struct {
	Role           string `json:"role"`
	Installed      bool   `json:"installed"`
	InstalledBytes int64  `json:"installedBytes"`
	DownloadBytes  int64  `json:"downloadBytes,omitempty"`
}

func supported(engine string) bool { return engine == "mrtt" || engine == "qwdtt" }

func validRole(engine, role string) bool {
	return role == "" || supported(engine) && (role == "server" || role == "client")
}

func opposite(role string) string {
	if role == "server" {
		return "client"
	}
	return "server"
}

func binaryRole(engine, name string) string {
	if name == engine+"-server" {
		return "server"
	}
	if name == engine+"-client" || engine == "mrtt" && name == "mdtt-client" {
		return "client"
	}
	return ""
}

func names(engine, role string) []string {
	bins := []string{engine + "-" + role}
	if engine == "mrtt" && role == "client" {
		bins = append(bins, "mdtt-client")
	}
	return bins
}

func (m *Manager) roleStatus(engine string, manifest *Manifest) []RoleStatus {
	if !supported(engine) {
		return nil
	}
	var result []RoleStatus
	for _, role := range []string{"server", "client"} {
		st := RoleStatus{Role: role, Installed: m.HasBinary(engine, engine+"-"+role)}
		for _, bin := range names(engine, role) {
			if info, err := os.Stat(m.BinaryPath(engine, bin)); err == nil {
				st.InstalledBytes += info.Size()
			}
		}
		if manifest != nil {
			st.DownloadBytes = manifest.Engines[engine].Artifacts[m.arch+"/"+role].Size
		}
		result = append(result, st)
	}
	return result
}

// Empty means both roles. Requests only add roles, never remove them.
func (m *Manager) selection(engine, add string) string {
	if !supported(engine) {
		return ""
	}
	server := add == "server" || m.HasBinary(engine, engine+"-server")
	client := add == "client" || m.HasBinary(engine, engine+"-client")
	if server == client {
		return ""
	}
	if server {
		return "server"
	}
	return "client"
}

func (m *Manager) keepRole(stage, engine, role string) ([]string, error) {
	var kept []string
	for _, bin := range names(engine, role) {
		if !m.HasBinary(engine, bin) {
			continue
		}
		src, dst := m.BinaryPath(engine, bin), filepath.Join(stage, bin)
		if err := os.Link(src, dst); err != nil {
			in, err := os.Open(src)
			if err != nil {
				return nil, err
			}
			defer in.Close()
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(out, in)
			closeErr := out.Close()
			if err != nil {
				return nil, err
			}
			if closeErr != nil {
				return nil, closeErr
			}
		}
		kept = append(kept, bin)
	}
	return kept, nil
}

func (m *Manager) Delete(engine string) error { return m.DeleteRole(engine, "") }

func (m *Manager) DeleteRole(engine, role string) error {
	m.operations.Lock()
	defer m.operations.Unlock()
	if !isSafeName(engine) || !validRole(engine, role) {
		return errors.New("неизвестное ядро или роль")
	}
	for _, st := range m.roleStatus(engine, nil) {
		if (role == "" || role == st.Role) && st.Installed && m.guards[engine] != nil {
			if err := m.guards[engine](engine, st.Role); err != nil {
				return err
			}
		}
	}
	if role == "" || !m.HasBinary(engine, engine+"-"+opposite(role)) {
		return os.RemoveAll(filepath.Join(m.baseDir, engine))
	}
	meta, err := m.readInstalledMeta(engine)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(m.baseDir, ".stage-"+engine+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	meta.Binaries, err = m.keepRole(stage, engine, opposite(role))
	if err != nil {
		return err
	}
	if len(meta.Binaries) == 0 {
		return fmt.Errorf("не удалось сохранить роль %s", opposite(role))
	}
	meta.Engine = engine
	meta.SHA256 = ""
	return m.activate(stage, meta)
}
