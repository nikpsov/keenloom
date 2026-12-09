package qwdtt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goRuntime "runtime"
	"strconv"
	"strings"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/runtime"
)

type ClientConfig struct {
	Host            string   `json:"host"`
	PeerPort        int      `json:"peerPort"`
	DTLSPort        int      `json:"dtlsPort,omitempty"`
	DirectPort      int      `json:"directPort,omitempty"`
	RawPortExplicit bool     `json:"rawPortExplicit,omitempty"`
	Password        string   `json:"password"`
	VKHashes        []string `json:"vkHashes"`
	Workers         int      `json:"workers"`
	TurnTransport   string   `json:"turnTransport,omitempty"` // "udp" | "tcp"
	Obfs            string   `json:"obfs,omitempty"`          // "audio" | "video"
	GoDNS           string   `json:"goDns,omitempty"`         // "yandex" | "cloudflare" | "google" | "doh-yandex" | "operator"
	DeviceID        string   `json:"deviceId,omitempty"`
}

type ServerConfig struct {
	ExternalHost   string `json:"externalHost"`
	UDPPort        int    `json:"udpPort"`
	RawPort        int    `json:"rawPort,omitempty"`
	Subnet         string `json:"subnet"`      // "10.77.66.1/24"
	DNS            string `json:"dns"`         // "8.8.8.8"
	NATOutIface    string `json:"natOutIface"` // "" = auto
	AccessMode     string `json:"accessMode,omitempty"` // "full" | "internet"
	DefaultHash    string `json:"defaultVkHash,omitempty"`
	DefaultWorkers int    `json:"defaultWorkers,omitempty"`
}

type Adapter struct {
	rawConf engines.RawConfTracker
}

func NewAdapter() *Adapter { return &Adapter{} }

func (a *Adapter) Name() string { return "qwdtt" }

func (a *Adapter) RequiredBinaries(role string, _ json.RawMessage) []string {
	if role == engines.RoleServer {
		return []string{"qwdtt-server"}
	}
	return []string{"qwdtt-client"}
}

func (a *Adapter) DecodeLink(raw string) (*engines.DecodedLink, error) {
	p, err := DecodeLink(raw)
	if err != nil {
		return nil, err
	}
	peerPort := p.DTLSPort
	if p.RawPort > 0 {
		peerPort = p.RawPort
	}
	workers := engines.NormalizeWorkers(p.Workers, goRuntime.GOARCH)
	cfgBytes, _ := json.Marshal(ClientConfig{
		Host:            p.Host,
		PeerPort:        peerPort,
		DTLSPort:        p.DTLSPort,
		DirectPort:      p.DirectPort,
		RawPortExplicit: p.RawPort > 0,
		Password:        p.Password,
		VKHashes:        p.VKHashes,
		Workers:         workers,
		TurnTransport:   "udp",
		Obfs:            "audio",
		GoDNS:           "yandex",
	})
	return &engines.DecodedLink{
		Engine:              "qwdtt",
		Name:                p.Name,
		Host:                p.Host,
		PeerPort:            peerPort,
		HasServerBinding:    false,
		NeedsLocalAccount:   true,
		SuggestedAuthMode:   engines.AuthLocalAccount,
		SuggestedClientConf: cfgBytes,
	}, nil
}

func (a *Adapter) EncodeUserLink(inst *engines.Instance, user *engines.ServerUser, _ string) (string, error) {
	var cfg ServerConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return "", err
	}
	var hashes []string
	if user.VKHash != "" {
		hashes = append(hashes, user.VKHash)
	} else if cfg.DefaultHash != "" {
		hashes = append(hashes, cfg.DefaultHash)
	}
	workers := user.MaxWorkers
	if workers <= 0 {
		workers = cfg.DefaultWorkers
	}
	workers = engines.NormalizeWorkers(workers, goRuntime.GOARCH)
	dtlsPort := cfg.UDPPort
	if dtlsPort <= 0 {
		dtlsPort = 56100
	}
	rawPort := cfg.RawPort
	if rawPort <= 0 {
		rawPort = dtlsPort + 1
	}
	return EncodeLink(LinkPayload{
		Scheme:     "qwdtt",
		Name:       user.Name,
		Host:       cfg.ExternalHost,
		DTLSPort:   dtlsPort,
		RawPort:    rawPort,
		ClientPort: 9000,
		Workers:    workers,
		Mode:       "raw",
		Password:   user.Password,
		VKHashes:   hashes,
	})
}

func (a *Adapter) BuildClientSpec(
	ctx context.Context,
	inst *engines.Instance,
	tunSockPath, runDir string,
	bins engines.BinaryLookup,
	fetchTurn engines.TurnFetcher,
) (*runtime.ProcessSpec, error) {
	var cfg ClientConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return nil, fmt.Errorf("parse qwdtt client config: %w", err)
	}
	if cfg.Host == "" || cfg.Password == "" {
		return nil, errors.New("qwdtt client: не заданы host или password")
	}
	if cfg.PeerPort == 0 {
		cfg.PeerPort = 56100
	}
	cfg.Workers = engines.NormalizeWorkers(cfg.Workers, goRuntime.GOARCH)

	if cfg.DeviceID == "" {
		hostname, _ := os.Hostname()
		if hostname == "" {
			hostname = "keenloom"
		}
		cfg.DeviceID = "kl-" + hostname + "-" + inst.ID
	}

	bin := bins("qwdtt", "qwdtt-client")
	args := []string{
		"-mode", "rawtun",
		"-peer", fmt.Sprintf("%s:%d", cfg.Host, cfg.PeerPort),
		"-password", cfg.Password,
		"-device-id", cfg.DeviceID,
		"-n", strconv.Itoa(cfg.Workers),
		"-tun-fd-sock", tunSockPath,
	}

	if inst.AuthMode == engines.AuthVKTeams {
		// Нативный режим VK Teams из qwdtt-client 1.5.0: создаёт отдельного гостя на каждые 9 воркеров,
		// кеширует креды на диске до 2ч и не требует аккаунта VK или ссылок на звонки.
		cachePath := filepath.Join(runDir, "teams-creds-"+inst.ID+".json")
		args = append(args, "-vk-auth", "teams", "-teams-cache", cachePath)
	} else {
		if len(inst.AccountIDs) == 0 {
			return nil, errors.New("qwdtt client: выберите локальный аккаунт VK / MAX или режим VK Teams")
		}
		u, p, urls, err := fetchTurn(ctx, inst.AccountIDs[0], false)
		if err != nil {
			return nil, fmt.Errorf("получение TURN для qwdtt: %w", err)
		}
		hashKey := "local"
		if len(cfg.VKHashes) > 0 {
			hashKey = cfg.VKHashes[0]
		}
		credsPath := filepath.Join(runDir, "creds-"+inst.ID+".json")
		credsObj := map[string]any{
			"hashes": map[string]any{
				hashKey: map[string]any{"u": u, "p": p, "urls": urls},
			},
		}
		rawCreds, _ := json.Marshal(credsObj)
		if err := config.WriteFileAtomic(credsPath, rawCreds, 0o600); err != nil {
			return nil, err
		}
		args = append(args, "-vk-auth", "account", "-vk", hashKey, "-vk-creds-file", credsPath)
	}
	if cfg.TurnTransport == "tcp" {
		args = append(args, "-turn-transport", "tcp")
	}
	if cfg.Obfs == "video" {
		args = append(args, "-obfs", cfg.Obfs)
	}
	if d := strings.TrimSpace(cfg.GoDNS); d != "" && d != "yandex" {
		args = append(args, "-go-dns", d)
	}

	return &runtime.ProcessSpec{
		ID:              inst.ID,
		Binary:          bin,
		Args:            args,
		FatalSignatures: a.FatalLogSignatures(),
	}, nil
}

func (a *Adapter) BuildServerSpec(
	_ context.Context,
	inst *engines.Instance,
	stateDir string,
	bins engines.BinaryLookup,
	_ []engines.AccountWithSecret,
) (*runtime.ProcessSpec, engines.ServerFirewallPorts, error) {
	var cfg ServerConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return nil, engines.ServerFirewallPorts{}, fmt.Errorf("parse qwdtt server config: %w", err)
	}
	if cfg.UDPPort == 0 {
		cfg.UDPPort = 56100
	}
	if cfg.Subnet == "" {
		cfg.Subnet = "10.73.0.1/24"
	}
	if cfg.DNS == "" {
		cfg.DNS = "8.8.8.8"
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	// Записываем passwords.json в родном формате Database (map[password]*PasswordEntry) qwdtt-server.
	if err := syncQWDTTPasswordsDB(filepath.Join(stateDir, "passwords.json"), inst.Users); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	rawPort := cfg.RawPort
	if rawPort <= 0 {
		rawPort = cfg.UDPPort + 1
	}
	bin := bins("qwdtt", "qwdtt-server")
	args := []string{
		"-no-nat",
		"-raw-only",
		"-listen", fmt.Sprintf("0.0.0.0:%d", cfg.UDPPort),
		"-listen-raw", fmt.Sprintf("0.0.0.0:%d", rawPort),
		"-raw-iface", inst.KernelIface,
		"-tun-addr", cfg.Subnet,
		"-config-dir", stateDir,
		"-dns", cfg.DNS,
	}

	fw := engines.ServerFirewallPorts{
		UDPPort:       cfg.UDPPort,
		ExtraUDPPorts: []int{rawPort},
		Subnet:        cfg.Subnet,
		NATOutIface:   cfg.NATOutIface,
		AccessMode:    cfg.AccessMode,
	}
	return &runtime.ProcessSpec{
		ID:              inst.ID,
		Binary:          bin,
		Args:            args,
		WorkDir:         stateDir,
		FatalSignatures: a.FatalLogSignatures(),
	}, fw, nil
}

func syncQWDTTPasswordsDB(passwordsPath string, users []engines.ServerUser) error {
	var db struct {
		Passwords map[string]map[string]any `json:"passwords"`
		Devices   map[string]any            `json:"devices"`
	}
	if existing, err := os.ReadFile(passwordsPath); err == nil {
		_ = json.Unmarshal(existing, &db)
	}
	if db.Devices == nil {
		db.Devices = map[string]any{}
	}
	prev := db.Passwords
	next := make(map[string]map[string]any, len(users))
	for _, u := range users {
		entry := map[string]any{
			"label":          u.Name,
			"max_devices":    10,
			"vk_hash":        u.VKHash,
			"is_deactivated": !u.Enabled,
		}
		if old, ok := prev[u.Password]; ok {
			for _, k := range []string{"device_id", "device_ids", "down_bytes", "up_bytes"} {
				if v, exists := old[k]; exists {
					entry[k] = v
				}
			}
		}
		next[u.Password] = entry
	}
	db.Passwords = next
	raw, err := json.MarshalIndent(db, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(passwordsPath, append(raw, '\n'), 0o600)
}

func (a *Adapter) HandleControlLine(
	ctx context.Context,
	inst *engines.Instance,
	line string,
	stdin io.Writer,
	fetchTurn engines.TurnFetcher,
	onRawConf func(ip, dns string, mtu int),
) error {
	if ip, dns, mtu, ok := a.rawConf.Feed(inst.ID, line, 1280); ok {
		if onRawConf != nil {
			onRawConf(ip, dns, mtu)
		}
		return nil
	}
	if strings.HasPrefix(line, "VK_AUTH_REQUIRED|") && inst.AuthMode != engines.AuthVKTeams && len(inst.AccountIDs) > 0 {
		hash := strings.TrimPrefix(line, "VK_AUTH_REQUIRED|")
		u, p, urls, err := fetchTurn(ctx, inst.AccountIDs[0], true)
		if err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"u": u, "p": p, "urls": urls})
		_, err = fmt.Fprintf(stdin, "TURN_CREDS|%s|%s\n", hash, base64.StdEncoding.EncodeToString(payload))
		return err
	}
	return nil
}

func (a *Adapter) FatalLogSignatures() []string {
	return []string{
		"error 401: Unauthorized",
		"TURN Allocate: Allocate error",
		"failed to allocate TURN",
		"all streams down",
		"сессия разорвана",
	}
}
