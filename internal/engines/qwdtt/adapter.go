package qwdtt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

// Каноническая 4-портовая схема qWDTT (соответствует SpaceNeuroX/proxy-turn-vk-android):
//   - DTLS   = peer + 0 (56000): ping/diag сервера и WG-over-DTLS
//   - WG     = peer + 1 (56001): внутренний loopback UDP-порт WireGuard (127.0.0.1)
//   - Direct = peer + 2 (56002): UDP-порт WG без DTLS (-notls)
//   - RAW    = peer + 3 (56003): UDP-порт RAW-IP туннеля (-raw-only / Dual / -mode rawtun)
const (
	DefaultPeerPort = 56000
	OffsetWGPort    = 1
	OffsetDirect    = 2
	OffsetRawPort   = 3
	DefaultMTU      = 1280

	ModeRaw  = "raw"
	ModeWG   = "wg"
	ModeDual = "dual"
)

// NormalizeServerMode приводит режим сервера к одному из raw|wg|dual.
// Пустое значение трактуется как "raw" для 100% обратной совместимости со старыми конфигами.
func NormalizeServerMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeWG:
		return ModeWG
	case ModeDual:
		return ModeDual
	default:
		return ModeRaw
	}
}

// NormalizeClientMode приводит режим клиента к raw|wg (по умолчанию raw).
func NormalizeClientMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), ModeWG) {
		return ModeWG
	}
	return ModeRaw
}

type ClientConfig struct {
	Host            string   `json:"host"`
	Mode            string   `json:"mode,omitempty"`  // "raw" (default) | "wg"
	NoTLS           bool     `json:"noTls,omitempty"` // Direct (-notls) для mode="wg"
	PeerPort        int      `json:"peerPort"`        // RAW-порт (или fallback для старых конфигов)
	DTLSPort        int      `json:"dtlsPort,omitempty"`
	WGPort          int      `json:"wgPort,omitempty"`
	DirectPort      int      `json:"directPort,omitempty"`
	RawPortExplicit bool     `json:"rawPortExplicit,omitempty"`
	Password        string   `json:"password"`
	VKHashes        []string `json:"vkHashes"`
	Workers         int      `json:"workers"`
	TurnTransport   string   `json:"turnTransport,omitempty"` // "udp" | "tcp"
	Obfs            string   `json:"obfs,omitempty"`          // "audio" | "video" | "unified"
	GoDNS           string   `json:"goDns,omitempty"`         // "yandex" | "cloudflare" | "google" | "doh-yandex" | "operator"
	DeviceID        string   `json:"deviceId,omitempty"`
}

type ServerConfig struct {
	ExternalHost   string `json:"externalHost"`
	Mode           string `json:"mode,omitempty"`         // "raw" (default) | "wg" | "dual"
	UDPPort        int    `json:"udpPort"`                // DTLS-порт (peer + 0)
	WGPort         int    `json:"wgPort,omitempty"`       // внутренний loopback WG-порт (peer + 1)
	DirectPort     int    `json:"directPort,omitempty"`   // Direct -notls порт (peer + 2); < 0 = выкл
	RawPort        int    `json:"rawPort,omitempty"`      // RAW-порт (peer + 3)
	Subnet         string `json:"subnet"`                 // "10.77.66.1/24"
	DNSMode        string `json:"dnsMode,omitempty"`      // "auto" | "custom" | "passthrough"
	DNS            string `json:"dns,omitempty"`          // "192.168.1.1:5353" / "1.1.1.1"
	DNSIntercept   *bool  `json:"dnsIntercept,omitempty"` // nil = true для auto/custom
	NATOutIface    string `json:"natOutIface"`            // "" = auto
	AccessMode     string `json:"accessMode,omitempty"`   // "full" | "internet"
	RoutingPolicy  string `json:"routingPolicy,omitempty"`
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
	mode := ModeRaw
	noTLS := false
	if p.Scheme == "wdtt" || strings.EqualFold(p.Mode, ModeWG) {
		mode = ModeWG
		noTLS = p.DirectPort > 0
	}

	peerPort := p.DTLSPort
	if mode == ModeRaw {
		if p.RawPort > 0 {
			peerPort = p.RawPort
		}
	} else if noTLS && p.DirectPort > 0 {
		peerPort = p.DirectPort
	}

	workers := engines.NormalizeWorkers(p.Workers, goRuntime.GOARCH)
	cfgBytes, _ := json.Marshal(ClientConfig{
		Host:            p.Host,
		Mode:            mode,
		NoTLS:           noTLS,
		PeerPort:        peerPort,
		DTLSPort:        p.DTLSPort,
		WGPort:          p.WGPort,
		DirectPort:      p.DirectPort,
		RawPortExplicit: p.RawPort > 0,
		Password:        p.Password,
		VKHashes:        p.VKHashes,
		Workers:         workers,
		TurnTransport:   "udp",
		Obfs:            "unified",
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

func (a *Adapter) resolveServerPorts(cfg ServerConfig) (mode string, dtlsPort, wgPort, directPort, rawPort int) {
	mode = NormalizeServerMode(cfg.Mode)
	dtlsPort = cfg.UDPPort
	if dtlsPort <= 0 {
		dtlsPort = DefaultPeerPort
	}
	if mode == ModeWG || mode == ModeDual {
		wgPort = cfg.WGPort
		if wgPort <= 0 {
			wgPort = dtlsPort + OffsetWGPort
		}
		if cfg.DirectPort > 0 {
			directPort = cfg.DirectPort
		} else if cfg.DirectPort == 0 {
			directPort = dtlsPort + OffsetDirect
		}
	}
	if mode == ModeRaw || mode == ModeDual {
		rawPort = cfg.RawPort
		if rawPort <= 0 {
			rawPort = dtlsPort + OffsetRawPort
		}
	}
	return mode, dtlsPort, wgPort, directPort, rawPort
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
	mode, dtlsPort, wgPort, directPort, rawPort := a.resolveServerPorts(cfg)
	linkMode := ModeRaw
	if mode == ModeWG {
		linkMode = ModeWG
	}
	return EncodeLink(LinkPayload{
		Scheme:     "qwdtt",
		Name:       user.Name,
		Host:       cfg.ExternalHost,
		DTLSPort:   dtlsPort,
		WGPort:     wgPort,
		DirectPort: directPort,
		RawPort:    rawPort,
		ClientPort: 9000,
		Workers:    workers,
		Mode:       linkMode,
		Password:   user.Password,
		VKHashes:   hashes,
	})
}

// EncodeWDTTUserLink возвращает классическую ссылку wdtt:// для клиентов, работающих
// только через GETCONF/WireGuard (YPtun, vk-turn-proxy-ios). Доступна в режимах wg и dual.
func (a *Adapter) EncodeWDTTUserLink(inst *engines.Instance, user *engines.ServerUser) (string, error) {
	var cfg ServerConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return "", err
	}
	mode, dtlsPort, wgPort, _, _ := a.resolveServerPorts(cfg)
	if mode == ModeRaw {
		return "", nil
	}
	var hashes []string
	if user.VKHash != "" {
		hashes = append(hashes, user.VKHash)
	} else if cfg.DefaultHash != "" {
		hashes = append(hashes, cfg.DefaultHash)
	}
	return EncodeLink(LinkPayload{
		Scheme:     "wdtt",
		Name:       user.Name,
		Host:       cfg.ExternalHost,
		DTLSPort:   dtlsPort,
		WGPort:     wgPort,
		ClientPort: 9000,
		Mode:       ModeWG,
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
	mode := NormalizeClientMode(cfg.Mode)
	targetPort := cfg.PeerPort
	if mode == ModeWG {
		if cfg.NoTLS {
			if cfg.DirectPort > 0 {
				targetPort = cfg.DirectPort
			} else if cfg.DTLSPort > 0 {
				targetPort = cfg.DTLSPort + OffsetDirect
			} else if targetPort == 0 {
				targetPort = DefaultPeerPort + OffsetDirect
			}
		} else {
			if cfg.DTLSPort > 0 {
				targetPort = cfg.DTLSPort
			} else if targetPort == 0 {
				targetPort = DefaultPeerPort
			}
		}
	} else if targetPort == 0 {
		targetPort = DefaultPeerPort + OffsetRawPort
	}
	cfg.Workers = engines.NormalizeWorkers(cfg.Workers, goRuntime.GOARCH)

	if cfg.DeviceID == "" {
		cfg.DeviceID = engines.DefaultDeviceID(inst.ID)
	}

	bin := bins("qwdtt", "qwdtt-client")
	var args []string
	if mode == ModeWG {
		args = []string{
			"-mode", "wgtun",
			"-listen", "127.0.0.1:0",
			"-peer", fmt.Sprintf("%s:%d", cfg.Host, targetPort),
			"-password", cfg.Password,
			"-device-id", cfg.DeviceID,
			"-n", strconv.Itoa(cfg.Workers),
			"-tun-fd-sock", tunSockPath,
		}
		if cfg.NoTLS {
			args = append(args, "-notls")
		}
	} else {
		args = []string{
			"-mode", "rawtun",
			"-peer", fmt.Sprintf("%s:%d", cfg.Host, targetPort),
			"-password", cfg.Password,
			"-device-id", cfg.DeviceID,
			"-n", strconv.Itoa(cfg.Workers),
			"-tun-fd-sock", tunSockPath,
		}
	}

	if inst.AuthMode == engines.AuthVKTeams {
		// Нативный режим VK Teams из qwdtt-client 1.5.0: создаёт отдельного гостя на каждые 9 воркеров,
		// кеширует креды на диске до 2ч и не требует аккаунта VK или ссылок на звонки.
		cachePath := engines.TeamsCachePath(runDir, inst.ID)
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
		credsPath, err := engines.WriteTurnCredsFile(runDir, inst.ID, hashKey, u, p, urls)
		if err != nil {
			return nil, err
		}
		args = append(args, "-vk-auth", "account", "-vk", hashKey, "-vk-creds-file", credsPath)
	}
	if cfg.TurnTransport == "tcp" {
		args = append(args, "-turn-transport", "tcp")
	}
	if cfg.Obfs == "video" || cfg.Obfs == "unified" {
		args = append(args, "-obfs", cfg.Obfs)
	}
	if d := strings.TrimSpace(cfg.GoDNS); d != "" && d != "yandex" {
		args = append(args, "-go-dns", d)
	}
	if bindIface := strings.TrimSpace(engines.BindIfaceFromContext(ctx)); bindIface != "" {
		if !SupportsBindIface(bin) {
			return nil, errors.New("установленное ядро qWDTT не поддерживает привязку к подключению — обновите ядро в «Настройки → Компоненты»")
		}
		args = append(args, "-bind-iface", bindIface)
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
		cfg.UDPPort = DefaultPeerPort
	}
	if cfg.Subnet == "" {
		cfg.Subnet = "10.73.0.1/24"
	}
	dnsCfg := engines.NormalizeServerDNS(cfg.DNSMode, cfg.DNS, cfg.DNSIntercept, cfg.Subnet)
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	// Записываем passwords.json в родном формате Database (map[password]*PasswordEntry) qwdtt-server.
	if err := syncQWDTTPasswordsDB(filepath.Join(stateDir, "passwords.json"), inst.Users); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	mode, dtlsPort, wgPort, directPort, rawPort := a.resolveServerPorts(cfg)
	bin := bins("qwdtt", "qwdtt-server")
	var (
		args          []string
		extraUDPPorts []int
		internalPorts []int
	)

	switch mode {
	case ModeWG:
		args = []string{
			"-no-nat",
			"-no-profile-api",
			"-listen", fmt.Sprintf("0.0.0.0:%d", dtlsPort),
			"-wg-port", strconv.Itoa(wgPort),
			"-wg-iface", inst.KernelIface,
			"-wg-addr", cfg.Subnet,
			"-config-dir", stateDir,
			"-dns", dnsCfg.ClientDNS,
		}
		internalPorts = append(internalPorts, wgPort)
		if directPort > 0 {
			args = append(args, "-listen-direct", fmt.Sprintf("0.0.0.0:%d", directPort))
			extraUDPPorts = append(extraUDPPorts, directPort)
		}
	case ModeDual:
		// Один OpkgTunN и одна подсеть: sharedTunMux обслуживает и RAW, и WG в одном процессе.
		args = []string{
			"-no-nat",
			"-no-profile-api",
			"-listen", fmt.Sprintf("0.0.0.0:%d", dtlsPort),
			"-wg-port", strconv.Itoa(wgPort),
			"-listen-raw", fmt.Sprintf("0.0.0.0:%d", rawPort),
			"-wg-iface", inst.KernelIface,
			"-wg-addr", cfg.Subnet,
			"-raw-iface", inst.KernelIface,
			"-tun-addr", cfg.Subnet,
			"-config-dir", stateDir,
			"-dns", dnsCfg.ClientDNS,
		}
		internalPorts = append(internalPorts, wgPort)
		if directPort > 0 {
			args = append(args, "-listen-direct", fmt.Sprintf("0.0.0.0:%d", directPort))
			extraUDPPorts = append(extraUDPPorts, directPort)
		}
		extraUDPPorts = append(extraUDPPorts, rawPort)
	default: // ModeRaw — без wireguard-go, без wgPort и без Direct
		args = []string{
			"-no-nat",
			"-raw-only",
			"-listen", fmt.Sprintf("0.0.0.0:%d", dtlsPort),
			"-listen-raw", fmt.Sprintf("0.0.0.0:%d", rawPort),
			"-raw-iface", inst.KernelIface,
			"-tun-addr", cfg.Subnet,
			"-config-dir", stateDir,
			"-dns", dnsCfg.ClientDNS,
		}
		extraUDPPorts = append(extraUDPPorts, rawPort)
	}

	dnsIntercept := dnsCfg.Intercept
	fw := engines.ServerFirewallPorts{
		UDPPort:          dtlsPort,
		ExtraUDPPorts:    extraUDPPorts,
		InternalUDPPorts: internalPorts,
		MTU:              DefaultMTU,
		Subnet:           cfg.Subnet,
		NATOutIface:      cfg.NATOutIface,
		AccessMode:       cfg.AccessMode,
		DNSMode:          dnsCfg.Mode,
		DNSTarget:        dnsCfg.TargetAddr,
		DNSIntercept:     &dnsIntercept,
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
	return engines.SyncPasswordsDB(passwordsPath, users, engines.PasswordsDBOptions{
		MaxDevices:    10,
		IncludeVKHash: true,
	})
}

func (a *Adapter) HandleControlLine(
	ctx context.Context,
	inst *engines.Instance,
	line string,
	stdin io.Writer,
	fetchTurn engines.TurnFetcher,
	onRawConf func(ip, dns string, mtu int),
) error {
	return engines.HandleCommonControlLine(ctx, &a.rawConf, 1280, inst, line, stdin, fetchTurn, onRawConf, func(i *engines.Instance) bool {
		return i.AuthMode != engines.AuthVKTeams
	})
}

func (a *Adapter) FatalLogSignatures() []string {
	return engines.CommonFatalLogSignatures("сессия разорвана")
}

// AdminSocketPaths возвращает пути Unix-сокета и файла токена локального Admin API qwdtt-server в tmpfs.
func AdminSocketPaths(runDir, instanceID string) (sockPath, tokenPath string) {
	return filepath.Join(runDir, "qwdtt-admin-"+instanceID+".sock"),
		filepath.Join(runDir, "qwdtt-admin-"+instanceID+".token")
}

// SupportsUnixAdmin проверяет по meta.json рядом с бинарником qwdtt-server, поддерживает ли ядро
// -admin-listen unix:<path> (появилось в 1.5.1-kl4). Для старых ядер возвращает false, чтобы не ломать запуск.
func SupportsUnixAdmin(binPath string) bool {
	if goRuntime.GOOS != "linux" || strings.TrimSpace(binPath) == "" {
		return false
	}
	metaPath := filepath.Join(filepath.Dir(binPath), "meta.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	return versionSupportsUnixAdmin(meta.Version)
}

// SupportsBindIface проверяет по meta.json рядом с бинарником qwdtt-client, поддерживает ли ядро
// флаг -bind-iface (появился в 1.5.1-kl9).
func SupportsBindIface(binPath string) bool {
	if strings.TrimSpace(binPath) == "" {
		return false
	}
	metaPath := filepath.Join(filepath.Dir(binPath), "meta.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		// В тестах и при ручном запуске без meta.json не блокируем.
		return goRuntime.GOOS != "linux"
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	return versionAtLeast(meta.Version, 1, 5, 1, 9)
}

func versionSupportsUnixAdmin(ver string) bool {
	return versionAtLeast(ver, 1, 5, 1, 4)
}

func versionAtLeast(ver string, minMaj, minMin, minPat, minKL int) bool {
	v := strings.ToLower(strings.TrimSpace(ver))
	if v == "" {
		return false
	}
	if v == "manual" || v == "manual-upload" {
		return true
	}
	// Разбираем "X.Y.Z-klN"
	base, suffix, hasDash := strings.Cut(strings.TrimPrefix(v, "v"), "-")
	parts := strings.Split(base, ".")
	if len(parts) < 3 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return false
	}
	if maj > minMaj || (maj == minMaj && min > minMin) || (maj == minMaj && min == minMin && pat > minPat) {
		return true
	}
	if maj == minMaj && min == minMin && pat == minPat && hasDash && strings.HasPrefix(suffix, "kl") {
		n, err := strconv.Atoi(strings.TrimPrefix(suffix, "kl"))
		return err == nil && n >= minKL
	}
	return false
}

// AttachUnixAdmin создаёт одноразовый токен в runDir (tmpfs) и добавляет флаги -admin-listen unix:...
// к процессу qwdtt-server для безопасного on-demand опроса статуса пользователей без TCP-порта и TLS.
func AttachUnixAdmin(spec *runtime.ProcessSpec, runDir, instanceID string) error {
	if spec == nil || runDir == "" || instanceID == "" {
		return nil
	}
	sockPath, tokenPath := AdminSocketPaths(runDir, instanceID)
	_ = os.Remove(sockPath)
	var tok [24]byte
	if _, err := rand.Read(tok[:]); err != nil {
		return err
	}
	if err := config.WriteFileAtomic(tokenPath, []byte(hex.EncodeToString(tok[:])+"\n"), 0o600); err != nil {
		return err
	}
	spec.Args = append(spec.Args, "-admin-listen", "unix:"+sockPath, "-admin-token-file", tokenPath)
	return nil
}
