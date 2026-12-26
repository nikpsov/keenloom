package turnbroker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/accounts"
)

// Broker координирует получение TURN-лизов для локального клиента и проверку аккаунтов Vault.
type Broker struct {
	vault      *accounts.Vault
	vk         *VKClient
	max        *MAXClient
	teams      *VKTeamsClient
	boundTeams map[string]boundTeam

	mu     sync.Mutex
	cache  map[string]cachedLease
	acctMu map[string]*sync.Mutex // сериализует запросы и ротацию токена для одного accountID
}

type boundTeam struct {
	dns    string
	client *VKTeamsClient
}

type cachedLease struct {
	TURNLease
	generation uint64
}

func NewBroker(vault *accounts.Vault, vk *VKClient, max *MAXClient) *Broker {
	if vk == nil {
		vk = NewVKClient(nil)
	}
	if max == nil {
		max = NewMAXClient(nil)
	}
	return &Broker{
		vault:  vault,
		vk:     vk,
		max:    max,
		teams:  NewVKTeamsClient(nil),
		cache:  make(map[string]cachedLease),
		acctMu: make(map[string]*sync.Mutex),
	}
}

func (b *Broker) accountLock(accountID string) *sync.Mutex {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.acctMu == nil {
		b.acctMu = make(map[string]*sync.Mutex)
	}
	l := b.acctMu[accountID]
	if l == nil {
		l = &sync.Mutex{}
		b.acctMu[accountID] = l
	}
	return l
}

// Invalidate удаляет кэшированный TURN-лиз аккаунта (например, при удалении или обновлении токена).
func (b *Broker) Invalidate(accountID string) {
	b.mu.Lock()
	delete(b.cache, accountID)
	// Сохраняем блокировку для незавершённых запросов.
	b.mu.Unlock()
}

// AcquireVKTeams получает TURN-лиз анонимно через гостевой звонок VK Teams (без аккаунта VK).
func (b *Broker) AcquireVKTeams(ctx context.Context, bypassCache bool) (TURNLease, error) {
	return b.AcquireVKTeamsBound(ctx, bypassCache, BindOptions{})
}

// AcquireVKTeamsBound получает TURN-лиз через VK Teams с привязкой сокетов к указанному WAN-интерфейсу.
func (b *Broker) AcquireVKTeamsBound(ctx context.Context, bypassCache bool, bind BindOptions) (TURNLease, error) {
	return b.teamsFor(bind).FetchTURN(ctx, bypassCache)
}

func (b *Broker) teamsFor(bind BindOptions) *VKTeamsClient {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.teams == nil {
		b.teams = NewVKTeamsClient(nil)
	}
	if bind.Interface == "" {
		return b.teams
	}
	dns := strings.Join(normalizeDNSServers(bind.DNSServers), ",")
	if prev, ok := b.boundTeams[bind.Interface]; ok {
		if prev.dns == dns {
			return prev.client
		}
		prev.client.HTTPClient.CloseIdleConnections()
	}
	if b.boundTeams == nil {
		b.boundTeams = make(map[string]boundTeam)
	}
	client := NewVKTeamsClient(newBoundHTTPClient(bind, 15*time.Second))
	client.TeamsURL, client.CallsURL = b.teams.TeamsURL, b.teams.CallsURL
	client.teamsBudget = b.teams.teamsBudget
	b.boundTeams[bind.Interface] = boundTeam{dns, client}
	return client
}

func (b *Broker) ExchangeVKRemixSID(ctx context.Context, remixsid string) (string, error) {
	return b.vk.ExchangeRemixSID(ctx, remixsid)
}

func (b *Broker) CreateVKCallHash(ctx context.Context, accountID string) (string, error) {
	generation := b.vault.Generation(accountID)
	sec, err := b.vault.GetSecret(accountID)
	if err != nil {
		return "", err
	}
	if sec.Transport != "vk" {
		return "", errors.New("VK Creator требует аккаунт провайдера VK")
	}
	hash, err := b.vk.CreateCallHash(ctx, sec.Token)
	if err != nil && errors.Is(err, ErrAccountExpired) && parseRemixSID(sec.Cookies) != "" {
		newTok, rerr := b.vk.ExchangeRemixSID(ctx, sec.Cookies)
		if rerr != nil {
			return "", rerr
		}
		_ = b.vault.MutateCurrent(accountID, generation, func(s *accounts.AccountSecret) {
			s.Token = newTok
		})
		return b.vk.CreateCallHash(ctx, newTok)
	}
	return hash, err
}

// AcquireForAccount получает свежий TURN-лиз для конкретного аккаунта (с кэшем 90с).
// Сериализует параллельные cache-miss для одного accountID, защищая одноразовую ротацию токена MAX.
func (b *Broker) AcquireForAccount(ctx context.Context, accountID string, bypassCache bool) (TURNLease, error) {
	return b.AcquireForAccountBound(ctx, accountID, bypassCache, BindOptions{})
}

// AcquireForAccountBound получает TURN-лиз с опциональной привязкой HTTP/WS/DNS-сокетов к WAN-интерфейсу.
func (b *Broker) AcquireForAccountBound(ctx context.Context, accountID string, bypassCache bool, bind BindOptions) (TURNLease, error) {
	al := b.accountLock(accountID)
	al.Lock()
	defer al.Unlock()
	generation := b.vault.Generation(accountID)
	if generation == 0 {
		return TURNLease{}, accounts.ErrNotFound
	}
	if !bypassCache {
		b.mu.Lock()
		cached, ok := b.cache[accountID]
		b.mu.Unlock()
		if ok && cached.generation == generation && time.Now().Add(20*time.Second).Before(cached.ExpiresAt) {
			return cached.TURNLease, nil
		}
	}
	sec, err := b.vault.GetSecret(accountID)
	if err != nil {
		return TURNLease{}, err
	}

	saveConv := func(convID string) error {
		return b.vault.MutateCurrent(accountID, generation, func(s *accounts.AccountSecret) {
			s.ConversationID = convID
		})
	}
	saveToken := func(newTok string) error {
		return b.vault.MutateCurrent(accountID, generation, func(s *accounts.AccountSecret) {
			s.Token = newTok
		})
	}

	vkClient := b.vk
	maxClient := b.max
	if bind.Interface != "" {
		hc := newBoundHTTPClient(bind, 15*time.Second)
		vkCopy := *b.vk
		vkCopy.HTTPClient = hc
		vkClient = &vkCopy

		maxCopy := *b.max
		maxCopy.HTTPClient = hc
		maxCopy.NetDialer = newBoundDialer(bind, 15*time.Second)
		maxClient = &maxCopy
	}

	var lease TURNLease
	switch sec.Transport {
	case "vk":
		lease, err = vkClient.FetchTURN(ctx, sec, saveToken, saveConv)
	case "web", "app":
		lease, err = maxClient.FetchTURN(ctx, sec, saveToken, saveConv)
	default:
		return TURNLease{}, fmt.Errorf("неизвестный transport: %s", sec.Transport)
	}

	if err != nil {
		status := accounts.StatusError
		if errors.Is(err, ErrAccountExpired) {
			status = accounts.StatusExpired
		}
		_, _ = b.vault.UpdateCurrentStatus(accountID, generation, status, err.Error())
		return TURNLease{}, err
	}

	_, _ = b.vault.UpdateCurrentStatus(accountID, generation, accounts.StatusOK, "")
	b.mu.Lock()
	if b.vault.Generation(accountID) != generation {
		b.mu.Unlock()
		return TURNLease{}, accounts.ErrNotFound
	}
	b.cache[accountID] = cachedLease{lease, generation}
	b.mu.Unlock()

	return lease, nil
}

// CheckAccount выполняет живую проверку аккаунта без кэша и обновляет его статус в Vault.
func (b *Broker) CheckAccount(ctx context.Context, accountID string) (accounts.AccountMeta, TURNLease, error) {
	lease, err := b.AcquireForAccount(ctx, accountID, true)
	meta, _ := b.vault.GetMeta(accountID)
	return meta, lease, err
}
