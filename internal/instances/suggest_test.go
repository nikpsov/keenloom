package instances

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/engines/mrtt"
	"github.com/nikpsov/keenloom/internal/engines/qwdtt"
	"github.com/nikpsov/keenloom/internal/ndms"
	"github.com/nikpsov/keenloom/internal/netctrl"
)

func newTestManager(t *testing.T, sysPorts netctrl.UsedPorts, routerSubnets []ndms.IfaceSubnet) *Manager {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "instances.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	reg := engines.NewRegistry(mrtt.NewAdapter(), qwdtt.NewAdapter())
	m := NewManager(config.Paths{DataDir: dir, RunDir: dir}, store, reg, nil, nil, nil, nil, nil, nil)
	m.scanPortsFn = func() netctrl.UsedPorts { return sysPorts }
	m.listSubnetsFn = func(context.Context) ([]ndms.IfaceSubnet, error) { return routerSubnets, nil }
	return m
}

func TestSuggestAvoidsSystemAndExistingConflicts(t *testing.T) {
	// Имитируем занятые порты (например awg-manager на 56002/56003 и сторонний процесс на 56100/56101)
	// и занятую подсеть роутера 10.77.66.0/24.
	m := newTestManager(t,
		netctrl.UsedPorts{
			UDP: map[int]bool{56002: true, 56003: true, 56100: true, 56101: true},
			TCP: map[int]bool{56110: true},
		},
		[]ndms.IfaceSubnet{
			{Name: "Bridge0", Description: "Home", CIDR: "192.168.1.0/24"},
			{Name: "OpkgTun0", Description: "awg-manager", CIDR: "10.77.66.0/24"},
		},
	)

	// 1. Подбор для qwdtt: 56100 занят -> должен выбрать 56110 (и rawPort=56111), подсеть 10.77.67.1/24.
	s1 := m.Suggest(context.Background(), "qwdtt")
	if s1.Name != "server-qwdtt" || s1.UDPPort != 56110 || s1.RawPort != 56111 || s1.Subnet != "10.77.67.1/24" {
		t.Fatalf("unexpected qwdtt suggestion #1: %+v", s1)
	}

	// Создаём этот сервер.
	cfg1, _ := json.Marshal(map[string]any{
		"externalHost": "109.106.138.237",
		"udpPort":      s1.UDPPort,
		"subnet":       s1.Subnet,
	})
	if _, err := m.Create(context.Background(), engines.Instance{
		Name:    s1.Name,
		Role:    engines.RoleServer,
		Engine:  "qwdtt",
		Enabled: false,
		Config:  cfg1,
	}); err != nil {
		t.Fatalf("Create server #1: %v", err)
	}

	// 2. Повторный подбор для qwdtt: имя -> server-qwdtt-2, порт -> 56120/56121, подсеть -> 10.77.68.1/24, хост переиспользован.
	s2 := m.Suggest(context.Background(), "qwdtt")
	if s2.Name != "server-qwdtt-2" || s2.UDPPort != 56120 || s2.RawPort != 56121 || s2.Subnet != "10.77.68.1/24" || s2.ExternalHost != "109.106.138.237" {
		t.Fatalf("unexpected qwdtt suggestion #2: %+v", s2)
	}

	// 3. Подбор для mrtt: UDP 56120 свободен, TCP 56120 свободен -> bindPort == udpPort == 56120!
	sM := m.Suggest(context.Background(), "mrtt")
	if sM.Name != "server-mrtt" || sM.UDPPort != 56120 || sM.BindPort != 56120 || sM.Subnet != "10.77.68.1/24" {
		t.Fatalf("unexpected mrtt suggestion: %+v", sM)
	}
}

func TestValidateRejectsDuplicateNamePortsAndSubnets(t *testing.T) {
	m := newTestManager(t,
		netctrl.UsedPorts{
			UDP: map[int]bool{56003: true},
			TCP: map[int]bool{56009: true},
		},
		[]ndms.IfaceSubnet{
			{Name: "OpkgTun5", Description: "awg", CIDR: "10.88.0.0/24"},
		},
	)

	cfgBase, _ := json.Marshal(map[string]any{
		"externalHost": "1.2.3.4",
		"udpPort":      56200,
		"subnet":       "10.77.70.1/24",
	})
	created, err := m.Create(context.Background(), engines.Instance{
		Name:    "srv-qwdtt",
		Role:    engines.RoleServer,
		Engine:  "qwdtt",
		Enabled: false,
		Config:  cfgBase,
	})
	if err != nil {
		t.Fatalf("Create base server: %v", err)
	}

	// Дубликат имени (case-insensitive)
	cfgOther, _ := json.Marshal(map[string]any{"udpPort": 56300, "subnet": "10.77.71.1/24"})
	if _, err := m.Create(context.Background(), engines.Instance{
		Name: "SRV-QWDTT", Role: engines.RoleServer, Engine: "mrtt", Config: cfgOther,
	}); err == nil || !strings.Contains(err.Error(), "уже существует") {
		t.Fatalf("expected duplicate name error, got: %v", err)
	}

	// Конфликт с RAW-портом qWDTT (56201 = 56200+1)
	cfgRawConflict, _ := json.Marshal(map[string]any{"udpPort": 56201, "subnet": "10.77.71.1/24"})
	if _, err := m.Create(context.Background(), engines.Instance{
		Name: "srv-mrtt", Role: engines.RoleServer, Engine: "mrtt", Config: cfgRawConflict,
	}); err == nil || !strings.Contains(err.Error(), "56201") {
		t.Fatalf("expected RAW port 56201 conflict, got: %v", err)
	}

	// Конфликт с системным UDP портом (56003 — как у awg-manager)
	cfgSysPort, _ := json.Marshal(map[string]any{"udpPort": 56002, "subnet": "10.77.71.1/24"})
	if _, err := m.Create(context.Background(), engines.Instance{
		Name: "srv-qwdtt-2", Role: engines.RoleServer, Engine: "qwdtt", Config: cfgSysPort,
	}); err == nil || !strings.Contains(err.Error(), "56003") {
		t.Fatalf("expected system UDP 56003 conflict for qwdtt raw port, got: %v", err)
	}

	// Конфликт с подсетью роутера (10.88.0.0/24)
	cfgRouterSub, _ := json.Marshal(map[string]any{"udpPort": 56300, "subnet": "10.88.0.1/24"})
	if _, err := m.Create(context.Background(), engines.Instance{
		Name: "srv-mrtt-sub", Role: engines.RoleServer, Engine: "mrtt", Config: cfgRouterSub,
	}); err == nil || !strings.Contains(err.Error(), "OpkgTun5") {
		t.Fatalf("expected router subnet conflict with OpkgTun5, got: %v", err)
	}

	// Редактирование самого себя без смены порта/имени должно проходить без ложного конфликта.
	newName := "srv-qwdtt"
	if _, err := m.Update(context.Background(), created.ID, InstancePatch{Name: &newName}); err != nil {
		t.Fatalf("Update self failed unexpectedly: %v", err)
	}
}
