package instances

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

func TestInstanceManagerServerUsersAndMRTTLink(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()

	st, err := NewStore(paths.InstancesFile())
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := accounts.NewVault(paths.AccountsDir(), paths.VaultKeyFile())
	broker := turnbroker.NewBroker(vault, nil, nil)
	reg := engines.NewRegistry(mrtt.NewAdapter())
	coreMgr := cores.NewManager(filepath.Join(dir, "cores"), "aarch64-3.10", "", nil)
	mgr := NewManager(paths, st, reg, coreMgr, nil, vault, broker, exitreg.NewRegistry(nil), nil)

	srvCfg, _ := json.Marshal(mrtt.ServerConfig{
		ExternalHost: "home.keenetic.link",
		UDPPort:      56000,
		BindPort:     56002,
		Subnet:       "10.77.66.1/24",
	})
	inst, err := mgr.Create(context.Background(), engines.Instance{
		Name:       "home-host",
		Role:       engines.RoleServer,
		Engine:     "mrtt",
		Provider:   "vk",
		AccountIDs: []string{"vk-main"},
		Config:     srvCfg,
	})
	if err != nil {
		t.Fatalf("Create server: %v", err)
	}

	user, err := mgr.AddUser(context.Background(), inst.ID, engines.ServerUser{Name: "Дача KN-1713", MaxWorkers: 9})
	if err != nil {
		t.Fatalf("AddUser: %v", err)
	}

	link, err := mgr.UserLink(inst.ID, user.ID)
	if err != nil {
		t.Fatalf("UserLink: %v", err)
	}
	if !strings.HasPrefix(link, "mrtt://") {
		t.Fatalf("expected mrtt:// link, got %q", link)
	}

	// Декодируем сгенерированную ссылку обратно и убеждаемся в наличии Server-Binding SA!
	dec, err := reg.DecodeAny(link)
	if err != nil {
		t.Fatalf("DecodeAny: %v", err)
	}
	if !dec.HasServerBinding || dec.NeedsLocalAccount || dec.Host != "home.keenetic.link" {
		t.Fatalf("unexpected decoded server link: %+v", dec)
	}
}
