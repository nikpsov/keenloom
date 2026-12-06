package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// Paths инкапсулирует все пути хранения конфигов (флеш) и рантайм-файлов (tmpfs).
type Paths struct {
	DataDir string // по умолчанию /opt/etc/keenloom
	RunDir  string // по умолчанию /var/run/keenloom
}

func DefaultPaths() Paths {
	return Paths{
		DataDir: "/opt/etc/keenloom",
		RunDir:  "/var/run/keenloom",
	}
}

func (p Paths) EnsureDirs() error {
	dirs := []string{
		p.DataDir,
		p.AccountsDir(),
		p.StateDir(),
		p.RunDir,
		p.LogsDir(),
		p.SocketsDir(),
		p.PIDsDir(),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("mkdir %s: %w", d, err)
		}
	}
	return nil
}

func (p Paths) SettingsFile() string      { return filepath.Join(p.DataDir, "settings.json") }
func (p Paths) RCITokenFile() string      { return filepath.Join(p.DataDir, "rci.token") }
func (p Paths) VaultKeyFile() string      { return filepath.Join(p.DataDir, "vault.key") }
func (p Paths) AccountsDir() string       { return filepath.Join(p.DataDir, "accounts") }
func (p Paths) InstancesFile() string     { return filepath.Join(p.DataDir, "instances.json") }
func (p Paths) StateDir() string          { return filepath.Join(p.DataDir, "state") }
func (p Paths) LogsDir() string           { return filepath.Join(p.RunDir, "logs") }
func (p Paths) SocketsDir() string        { return filepath.Join(p.RunDir, "sockets") }
func (p Paths) PIDsDir() string           { return filepath.Join(p.RunDir, "pids") }
func (p Paths) HooksDir() string          { return filepath.Join(p.RunDir, "hooks") }
func (p Paths) RouterLimiterFile() string { return filepath.Join(p.RunDir, "router-login.json") }
