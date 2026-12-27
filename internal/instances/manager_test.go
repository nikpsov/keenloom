package instances

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/cores"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

func TestInstanceManagerServerUsersAndMRTTLink(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()

	modDir := paths.ModuleDir("vk-turn")
	st, err := NewStore(filepath.Join(modDir, "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := accounts.NewVault(filepath.Join(modDir, "accounts"), filepath.Join(modDir, "vault.key"))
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

	// Редактирование пользователя (имя и потоки)
	newName := "Офис"
	newWorkers := 18
	updated, err := mgr.UpdateUser(context.Background(), inst.ID, user.ID, UserPatch{
		Name:       &newName,
		MaxWorkers: &newWorkers,
	})
	if err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	if updated.Name != "Офис" || updated.MaxWorkers != 18 || updated.Password != user.Password {
		t.Fatalf("unexpected updated user: %+v", updated)
	}

	// Перевыпуск ключа пользователя
	rotated, err := mgr.RotateUserKey(context.Background(), inst.ID, user.ID)
	if err != nil {
		t.Fatalf("RotateUserKey: %v", err)
	}
	if rotated.Password == "" || rotated.Password == user.Password {
		t.Fatalf("expected rotated password to differ from old %q, got %q", user.Password, rotated.Password)
	}
}

func TestServerRequiresActiveUsersBeforeStart(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{DataDir: filepath.Join(dir, "etc"), RunDir: filepath.Join(dir, "run")}
	_ = paths.EnsureDirs()

	modDir := paths.ModuleDir("vk-turn")
	st, err := NewStore(filepath.Join(modDir, "instances.json"))
	if err != nil {
		t.Fatal(err)
	}
	vault, _ := accounts.NewVault(filepath.Join(modDir, "accounts"), filepath.Join(modDir, "vault.key"))
	broker := turnbroker.NewBroker(vault, nil, nil)
	reg := engines.NewRegistry(mrtt.NewAdapter())
	coreMgr := cores.NewManager(filepath.Join(dir, "cores"), "aarch64-3.10", "", nil)
	// Создаём фейковый бинарник ядра, чтобы проверка дошла до валидации активных пользователей.
	binPath := coreMgr.BinaryPath("mrtt", "mrtt-server")
	if err := config.WriteFileAtomic(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(paths, st, reg, coreMgr, nil, vault, broker, exitreg.NewRegistry(nil), nil)

	srvCfg, _ := json.Marshal(mrtt.ServerConfig{
		ExternalHost: "home.keenetic.link",
		UDPPort:      56000,
		BindPort:     56002,
		Subnet:       "10.77.66.1/24",
	})
	inst, err := mgr.Create(context.Background(), engines.Instance{
		Name:   "no-users-srv",
		Role:   engines.RoleServer,
		Engine: "mrtt",
		Config: srvCfg,
	})
	if err != nil {
		t.Fatalf("Create server: %v", err)
	}

	// Без пользователей запуск должен сразу вернуть ошибку без входа в цикл перезапусков.
	if err := mgr.SetEnabled(context.Background(), inst.ID, true); err == nil || !strings.Contains(err.Error(), "нет активных пользователей") {
		t.Fatalf("expected no active users error, got: %v", err)
	}

	// Добавляем пользователя, включаем флаг Enabled и отключаем последнего пользователя: сервер должен отключиться.
	u, err := mgr.AddUser(context.Background(), inst.ID, engines.ServerUser{Name: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := st.Get(inst.ID)
	stored.Enabled = true
	_, _ = st.Save(stored)

	disabled := false
	if _, err := mgr.UpdateUser(context.Background(), inst.ID, u.ID, UserPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("UpdateUser disable: %v", err)
	}
	after, _ := st.Get(inst.ID)
	if after.Enabled {
		t.Fatalf("expected server Enabled=false after disabling last active user")
	}
	if err := mgr.SetEnabled(context.Background(), inst.ID, true); err == nil || !strings.Contains(err.Error(), "нет активных пользователей") {
		t.Fatalf("expected no active users error when all users disabled, got: %v", err)
	}
}

func TestClientConfigNDMSFailureWithdrawsExit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "NDMS starting", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	exits := exitreg.NewRegistry(nil)
	inst := engines.Instance{ID: "test", Role: engines.RoleClient, NDMSIface: "OpkgTun5"}
	exits.Upsert(exitreg.ExitDescriptor{InstanceID: inst.ID, NDMSIface: inst.NDMSIface, State: "up"})
	var states []string
	m := &Manager{exits: exits, opkgTun: ndms.NewOpkgTunManager(ndms.NewClient(ndms.ClientOptions{BaseURL: srv.URL + "/rci"}), nil), onEvent: func(_ string, payload any) {
		states = append(states, payload.(engines.RuntimeStatus).State)
	}}
	if err := m.applyClientConfig(context.Background(), inst, "10.77.0.2", 1300); err == nil {
		t.Fatal("expected NDMS error")
	}
	if len(exits.List()) != 0 || strings.Join(states, ",") != "error" {
		t.Fatalf("exits=%v states=%v", exits.List(), states)
	}
}
