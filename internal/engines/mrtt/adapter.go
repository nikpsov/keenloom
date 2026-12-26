package mrtt

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	goRuntime "runtime"
	"strconv"
	"strings"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/engines"
	"github.com/nikpsov/keenloom/internal/runtime"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

type ClientConfig struct {
	Host          string        `json:"host"`
	PeerPort      int           `json:"peerPort"`
	Password      string        `json:"password"`
	Workers       int           `json:"workers"`
	TurnTransport string        `json:"turnTransport,omitempty"` // "udp" | "tcp"
	Obfs          string        `json:"obfs,omitempty"`          // "audio" | "video"
	NativeSRTP    string        `json:"nativeSrtp,omitempty"`    // "" | "auto" | "dtls" | "wrap"
	DeviceID      string        `json:"deviceId,omitempty"`
	SA            *ServerAccess `json:"sa,omitempty"`
}

type ServerConfig struct {
	ExternalHost   string `json:"externalHost"`
	UDPPort        int    `json:"udpPort"`
	BindPort       int    `json:"bindPort"`
	Subnet         string `json:"subnet"`                  // "10.77.66.1/24"
	DNSMode        string `json:"dnsMode,omitempty"`       // "auto" | "custom" | "passthrough"
	DNS            string `json:"dns,omitempty"`           // "192.168.1.1:5353" / "1.1.1.1"
	DNSIntercept   *bool  `json:"dnsIntercept,omitempty"`  // nil = true для auto/custom
	NATOutIface    string `json:"natOutIface"`             // "" = auto
	AccessMode     string `json:"accessMode,omitempty"`    // "full" | "internet"
	RoutingPolicy  string `json:"routingPolicy,omitempty"` // "" = системная, либо "Policy0", "Policy1", ...
	DefaultWorkers int    `json:"defaultWorkers,omitempty"`
}

type Adapter struct {
	rawConf engines.RawConfTracker
}

func NewAdapter() *Adapter { return &Adapter{} }

func (a *Adapter) Name() string { return "mrtt" }

func (a *Adapter) RequiredBinaries(role string, cfg json.RawMessage) []string {
	if role == engines.RoleServer {
		return []string{"mrtt-server"}
	}
	bins := []string{"mrtt-client"}
	var c ClientConfig
	if json.Unmarshal(cfg, &c) == nil && c.SA != nil && c.SA.DNS != "" {
		bins = append(bins, "mdtt-client")
	}
	return bins
}

func (a *Adapter) DecodeLink(raw string) (*engines.DecodedLink, error) {
	p, err := DecodeLink(raw)
	if err != nil {
		return nil, err
	}
	hasSA := p.SA != nil && p.SA.Pin != ""
	authMode := engines.AuthLocalAccount
	prov := ""
	hasMDTT := false
	if hasSA {
		authMode = engines.AuthServerBinding
		prov = p.SA.Provider
		hasMDTT = p.SA.DNS != ""
	}
	workers := engines.NormalizeWorkers(p.Workers, goRuntime.GOARCH)
	cfgBytes, _ := json.Marshal(ClientConfig{
		Host:          p.Host,
		PeerPort:      p.PeerPort,
		Password:      p.Password,
		Workers:       workers,
		TurnTransport: "udp",
		Obfs:          "audio",
		SA:            p.SA,
	})
	return &engines.DecodedLink{
		Engine:              "mrtt",
		Name:                p.Name,
		Host:                p.Host,
		PeerPort:            p.PeerPort,
		HasServerBinding:    hasSA,
		BindingProvider:     prov,
		HasMDTT:             hasMDTT,
		NeedsLocalAccount:   !hasSA,
		SuggestedAuthMode:   authMode,
		SuggestedClientConf: cfgBytes,
	}, nil
}

func (a *Adapter) EncodeUserLink(inst *engines.Instance, user *engines.ServerUser, stateDir string) (string, error) {
	var cfg ServerConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return "", err
	}
	_, _, _, pin, err := EnsureServerTLS(stateDir, cfg.ExternalHost)
	if err != nil {
		return "", err
	}
	prov := inst.Provider
	if prov == "" {
		prov = "vk"
	}
	bindPort := cfg.BindPort
	if bindPort == 0 {
		bindPort = 56002
	}
	workers := user.MaxWorkers
	if workers <= 0 {
		workers = cfg.DefaultWorkers
	}
	workers = engines.NormalizeWorkers(workers, goRuntime.GOARCH)
	payload := LinkPayload{
		Name:     user.Name,
		Host:     cfg.ExternalHost,
		PeerPort: cfg.UDPPort,
		Password: user.Password,
		Workers:  workers,
	}
	if len(inst.AccountIDs) > 0 {
		payload.SA = &ServerAccess{
			Pin:      pin,
			Provider: prov,
			BindPort: bindPort,
		}
	}
	return EncodeLink(payload)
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
		return nil, fmt.Errorf("parse mrtt client config: %w", err)
	}
	if cfg.Host == "" || cfg.Password == "" {
		return nil, errors.New("mrtt client: не заданы host или password")
	}
	if cfg.PeerPort == 0 {
		cfg.PeerPort = 56000
	}
	cfg.Workers = engines.NormalizeWorkers(cfg.Workers, goRuntime.GOARCH)
	if cfg.DeviceID == "" {
		cfg.DeviceID = engines.DefaultDeviceID(inst.ID)
	}

	bin := bins("mrtt", "mrtt-client")
	args := []string{
		"-mode", "rawtun",
		"-peer", fmt.Sprintf("%s:%d", cfg.Host, cfg.PeerPort),
		"-password", cfg.Password,
		"-device-id", cfg.DeviceID,
		"-n", strconv.Itoa(cfg.Workers),
		"-tun-fd-sock", tunSockPath,
	}
	if cfg.TurnTransport == "tcp" {
		args = append(args, "-turn-transport", "tcp")
	}
	if cfg.Obfs == "video" {
		args = append(args, "-obfs", "video")
	}
	if cfg.NativeSRTP == "auto" || cfg.NativeSRTP == "dtls" || cfg.NativeSRTP == "wrap" {
		args = append(args, "-native-srtp", cfg.NativeSRTP)
	}
	if bindIface := strings.TrimSpace(engines.BindIfaceFromContext(ctx)); bindIface != "" {
		if !SupportsBindIface(bin) {
			return nil, errors.New("установленное ядро MRTT не поддерживает привязку к подключению — обновите ядро в «Настройки → Компоненты»")
		}
		args = append(args, "-bind-iface", bindIface)
	}

	var env []string
	if inst.AuthMode == engines.AuthServerBinding && cfg.SA != nil && cfg.SA.Pin != "" {
		args = append(args, "-vk-auth", "account")
		prov := cfg.SA.Provider
		if prov == "" {
			prov = "vk"
		}
		bp := cfg.SA.BindPort
		if bp == 0 {
			bp = 56002
		}
		grant := DeriveBindingGrant(prov, cfg.Password)
		env = append(env,
			"MRTT_BINDING_PROVIDER="+prov,
			fmt.Sprintf("MRTT_BINDING_URL=https://%s:%d/api/turn-binding", cfg.Host, bp),
			"MRTT_BINDING_GRANT="+grant,
			"MRTT_BINDING_PIN="+cfg.SA.Pin,
		)
		if cfg.SA.DNS != "" && cfg.SA.DNSKey != "" {
			mdttBin := bins("mrtt", "mdtt-client")
			env = append(env,
				"MRTT_BINDING_DNS_DOMAIN="+cfg.SA.DNS,
				"MRTT_BINDING_DNS_KEY="+cfg.SA.DNSKey,
				"MRTT_DNS_TUNNEL_BIN="+mdttBin,
			)
		}
	} else if inst.AuthMode == engines.AuthVKTeams {
		// Нативный режим VK Teams из MRTT 1.6: создаёт отдельного гостя на каждые 9 воркеров,
		// кеширует креды на диске и не требует аккаунта VK или ссылок на звонки.
		cachePath := engines.TeamsCachePath(runDir, inst.ID)
		args = append(args, "-vk-auth", "teams", "-teams-cache", cachePath)
	} else {
		if len(inst.AccountIDs) == 0 {
			return nil, errors.New("для режима локального аккаунта выберите аккаунт VK / MAX или режим VK Teams")
		}
		accountRef := inst.AccountIDs[0]
		u, p, urls, err := fetchTurn(ctx, accountRef, false)
		if err != nil {
			return nil, fmt.Errorf("получение TURN (%s): %w", accountRef, err)
		}
		credsPath, err := engines.WriteTurnCredsFile(runDir, inst.ID, "local", u, p, urls)
		if err != nil {
			return nil, err
		}
		args = append(args, "-vk-auth", "account", "-vk", "local", "-vk-creds-file", credsPath)
	}

	return &runtime.ProcessSpec{
		ID:              inst.ID,
		Binary:          bin,
		Args:            args,
		Env:             env,
		FatalSignatures: a.FatalLogSignatures(),
	}, nil
}

func (a *Adapter) BuildServerSpec(
	ctx context.Context,
	inst *engines.Instance,
	stateDir string,
	bins engines.BinaryLookup,
	accs []engines.AccountWithSecret,
) (*runtime.ProcessSpec, engines.ServerFirewallPorts, error) {
	var cfg ServerConfig
	if err := json.Unmarshal(inst.Config, &cfg); err != nil {
		return nil, engines.ServerFirewallPorts{}, fmt.Errorf("parse mrtt server config: %w", err)
	}
	if cfg.UDPPort == 0 {
		cfg.UDPPort = 56000
	}
	if cfg.BindPort == 0 {
		cfg.BindPort = 56002
	}
	if cfg.Subnet == "" {
		cfg.Subnet = "10.77.66.1/24"
	}
	dnsCfg := engines.NormalizeServerDNS(cfg.DNSMode, cfg.DNS, cfg.DNSIntercept, cfg.Subnet)

	if goRuntime.GOOS == "linux" {
		// mrtt-server создаёт lock-файл в /run/lock; на части прошивок Entware каталога нет.
		_ = os.MkdirAll("/run/lock", 0o755)
	}

	certPath, keyPath, tokenPath, _, err := EnsureServerTLS(stateDir, cfg.ExternalHost)
	if err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	accDir := filepath.Join(stateDir, "accounts")
	accKey := filepath.Join(stateDir, "accounts.key")
	bindingsPath := filepath.Join(stateDir, "turn-bindings.json")
	passwordsPath := filepath.Join(stateDir, "passwords.json")

	// mrtt-server требует 0700 для accDir, 32-байтный base64 ключ (0600) и валидный JSON реестр привязок (0600).
	if err := ensureMRTTBindingFiles(accDir, accKey, bindingsPath); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	// Записываем passwords.json и worker-limits.json в родном формате mrtt-server.
	if err := syncMRTTPasswordsDB(passwordsPath, inst.Users); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}
	if err := syncMRTTWorkerLimits(filepath.Join(stateDir, "worker-limits.json"), inst.Users); err != nil {
		return nil, engines.ServerFirewallPorts{}, err
	}

	bin := bins("mrtt", "mrtt-server")
	// Импортируем аккаунты и выпускаем TURN-гранты, если бинарник установлен.
	if _, statErr := os.Stat(bin); statErr == nil && len(accs) > 0 {
		_ = syncMRTTProviderAccounts(ctx, bin, stateDir, accDir, accKey, bindingsPath, inst, cfg, accs)
	}

	// ВАЖНО: не передавать -no-web и -desired одновременно с -turn-bindings —
	// mrtt-server взаимоисключает эти режимы (--turn-bindings требует HTTPS admin API).
	args := []string{
		"-no-nat",
		"-listen", fmt.Sprintf("0.0.0.0:%d", cfg.UDPPort),
		"-admin-listen", fmt.Sprintf("0.0.0.0:%d", cfg.BindPort),
		"-admin-cert", certPath,
		"-admin-key", keyPath,
		"-admin-token-file", tokenPath,
		"-config-dir", stateDir,
		"-iface", inst.KernelIface,
		"-tun-addr", cfg.Subnet,
		"-dns", dnsCfg.ClientDNS,
		"-provider-accounts-dir", accDir,
		"-provider-key-file", accKey,
		"-turn-bindings", bindingsPath,
	}

	dnsIntercept := dnsCfg.Intercept
	fw := engines.ServerFirewallPorts{
		UDPPort:      cfg.UDPPort,
		TCPPort:      cfg.BindPort,
		Subnet:       cfg.Subnet,
		NATOutIface:  cfg.NATOutIface,
		AccessMode:   cfg.AccessMode,
		DNSMode:      dnsCfg.Mode,
		DNSTarget:    dnsCfg.TargetAddr,
		DNSIntercept: &dnsIntercept,
	}
	return &runtime.ProcessSpec{
		ID:              inst.ID,
		Binary:          bin,
		Args:            args,
		WorkDir:         stateDir,
		FatalSignatures: a.FatalLogSignatures(),
	}, fw, nil
}

func ensureMRTTBindingFiles(accDir, accKey, bindingsPath string) error {
	if err := os.MkdirAll(accDir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(accDir, 0o700)
	if _, err := os.Stat(accKey); errors.Is(err, os.ErrNotExist) {
		key := make([]byte, 32)
		if _, rerr := rand.Read(key); rerr != nil {
			return rerr
		}
		encoded := base64.StdEncoding.EncodeToString(key) + "\n"
		if werr := config.WriteFileAtomic(accKey, []byte(encoded), 0o600); werr != nil {
			return werr
		}
	}
	if _, err := os.Stat(bindingsPath); errors.Is(err, os.ErrNotExist) {
		if werr := config.WriteFileAtomic(bindingsPath, []byte("{\"sockets\":{},\"grants\":{}}\n"), 0o600); werr != nil {
			return werr
		}
	}
	return nil
}

func syncMRTTPasswordsDB(passwordsPath string, users []engines.ServerUser) error {
	return engines.SyncPasswordsDB(passwordsPath, users, engines.PasswordsDBOptions{
		MaxDevices: -1,
	})
}

// wrapKeyID вычисляет идентификатор ключа для worker-limits.json по контракту upstream MRTT:
// первые 8 байт SHA-256("WDTT-WRAP-ID-v1\x00" + password) в hex.
func wrapKeyID(password string) string {
	sum := sha256.Sum256([]byte("WDTT-WRAP-ID-v1\x00" + password))
	return hex.EncodeToString(sum[:8])
}

func syncMRTTWorkerLimits(limitsPath string, users []engines.ServerUser) error {
	payload := struct {
		Accounts map[string]int            `json:"accounts"`
		Configs  map[string]map[string]int `json:"configs"`
		Defaults map[string]string         `json:"defaults"`
	}{
		Accounts: map[string]int{},
		Configs:  map[string]map[string]int{},
		Defaults: map[string]string{},
	}
	for _, u := range users {
		if u.Password == "" || u.MaxWorkers <= 0 {
			continue
		}
		w := u.MaxWorkers
		if w > 100 {
			w = 100
		}
		id := wrapKeyID(u.Password)
		payload.Configs[id] = map[string]int{
			"vk":  w,
			"max": w,
		}
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomicIfChanged(limitsPath, append(raw, '\n'), 0o600)
}

func syncMRTTProviderAccounts(
	ctx context.Context,
	bin, stateDir, accDir, accKey, bindingsPath string,
	inst *engines.Instance,
	cfg ServerConfig,
	accs []engines.AccountWithSecret,
) error {
	_ = os.MkdirAll(accDir, 0o700)
	var accIDs []string
	for _, a := range accs {
		devID := strings.TrimSpace(a.Secret.DeviceID)
		if devID == "" {
			b := make([]byte, 8)
			_, _ = rand.Read(b)
			devID = "kl-" + hex.EncodeToString(b)
		}
		// Формируем структуру maxAccount в строгом соответствии с MRTT/server/provider_accounts.go
		var payload map[string]any
		if a.Meta.Provider == "vk" || a.Secret.Transport == "vk" {
			tok := strings.TrimSpace(a.Secret.Token)
			if tok == "" {
				continue
			}
			payload = map[string]any{
				"transport": "vk",
				"token":     tok,
				"device_id": devID,
			}
			if c := strings.TrimSpace(a.Secret.Cookies); c != "" {
				payload["cookies"] = c
			}
		} else {
			tr := a.Secret.Transport
			if tr != "web" && tr != "app" {
				tr = "web"
			}
			payload = map[string]any{
				"transport":       tr,
				"token":           a.Secret.Token,
				"device_id":       devID,
				"user_agent":      a.Secret.UserAgent,
				"conversation_id": a.Secret.ConversationID,
				"group_id":        a.Secret.GroupID,
			}
		}
		raw, _ := json.Marshal(payload)
		cmd := exec.CommandContext(ctx, bin,
			"-provider-accounts-dir", accDir,
			"-provider-key-file", accKey,
			"-turn-bindings", bindingsPath,
			"-provider-import", a.Meta.ID,
		)
		cmd.Stdin = bytes.NewReader(raw)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("[mrtt] provider-import %s failed: %v (%s)", a.Meta.ID, err, strings.TrimSpace(string(out)))
			continue
		}
		accIDs = append(accIDs, a.Meta.ID)
	}

	prov := inst.Provider
	if prov == "" {
		prov = "vk"
	}
	peer := fmt.Sprintf("%s:%d", cfg.ExternalHost, cfg.UDPPort)
	for _, u := range inst.Users {
		if !u.Enabled || len(accIDs) == 0 {
			continue
		}
		chosen := u.AccountPin
		if chosen == "" {
			chosen = turnbroker.RendezvousPick(u.ID, accIDs)
		}
		grantReq, _ := json.Marshal(map[string]any{
			"accounts": []string{chosen},
			"peer":     peer,
			"days":     365,
			"password": u.Password,
		})
		cmd := exec.CommandContext(ctx, bin,
			"-provider-accounts-dir", accDir,
			"-provider-key-file", accKey,
			"-turn-bindings", bindingsPath,
			"-issue-turn-binding",
		)
		cmd.Stdin = bytes.NewReader(grantReq)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("[mrtt] issue-turn-binding user=%s failed: %v (%s)", u.ID, err, strings.TrimSpace(string(out)))
		}
		// worker-limits.json уже синхронизирован напрямую через syncMRTTWorkerLimits в BuildServerSpec —
		// повторный запуск дочернего mrtt-server -worker-limits на каждого пользователя не нужен.
	}
	return nil
}

func (a *Adapter) HandleControlLine(
	ctx context.Context,
	inst *engines.Instance,
	line string,
	stdin io.Writer,
	fetchTurn engines.TurnFetcher,
	onRawConf func(ip, dns string, mtu int),
) error {
	return engines.HandleCommonControlLine(ctx, &a.rawConf, 1300, inst, line, stdin, fetchTurn, onRawConf, func(i *engines.Instance) bool {
		return i.AuthMode == engines.AuthLocalAccount
	})
}

func (a *Adapter) FatalLogSignatures() []string {
	return engines.CommonFatalLogSignatures("Подключение без авторизации отключено")
}

// SupportsBindIface проверяет по meta.json рядом с бинарником mrtt-client, поддерживает ли ядро
// флаг -bind-iface (появился в 1.8.0-kl7).
func SupportsBindIface(binPath string) bool {
	if strings.TrimSpace(binPath) == "" {
		return false
	}
	metaPath := filepath.Join(filepath.Dir(binPath), "meta.json")
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return goRuntime.GOOS != "linux"
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	return versionSupportsBindIface(meta.Version)
}

func versionSupportsBindIface(ver string) bool {
	v := strings.ToLower(strings.TrimSpace(ver))
	if v == "" {
		return false
	}
	if v == "manual" || v == "manual-upload" {
		return true
	}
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
	if maj > 1 || (maj == 1 && min > 8) || (maj == 1 && min == 8 && pat > 0) {
		return true
	}
	if maj == 1 && min == 8 && pat == 0 && hasDash && strings.HasPrefix(suffix, "kl") {
		n, err := strconv.Atoi(strings.TrimPrefix(suffix, "kl"))
		return err == nil && n >= 7
	}
	return false
}
