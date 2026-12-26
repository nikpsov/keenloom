package turnbroker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/accounts"
)

// Broker координирует получение TURN-лизов для локального клиента и проверку аккаунтов Vault.
type Broker struct {
	vault *accounts.Vault
	vk    *VKClient
	max   *MAXClient
	teams *VKTeamsClient

	mu     sync.Mutex
	cache  map[string]TURNLease
	acctMu map[string]*sync.Mutex // сериализует запросы и ротацию токена для одного accountID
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
		cache:  make(map[string]TURNLease),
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
	delete(b.acctMu, accountID)
	b.mu.Unlock()
}

// AcquireVKTeams получает TURN-лиз анонимно через гостевой звонок VK Teams (без аккаунта VK).
func (b *Broker) AcquireVKTeams(ctx context.Context, bypassCache bool) (TURNLease, error) {
	return b.AcquireVKTeamsBound(ctx, bypassCache, BindOptions{})
}

// AcquireVKTeamsBound получает TURN-лиз через VK Teams с привязкой сокетов к указанному WAN-интерфейсу.
func (b *Broker) AcquireVKTeamsBound(ctx context.Context, bypassCache bool, bind BindOptions) (TURNLease, error) {
	b.mu.Lock()
	if b.teams == nil {
		b.teams = NewVKTeamsClient(nil)
	}
	teams := b.teams
	b.mu.Unlock()
	if bind.Interface == "" {
		return teams.FetchTURN(ctx, bypassCache)
	}
	boundTeams := NewVKTeamsClient(newBoundHTTPClient(bind, 15*time.Second))
	boundTeams.TeamsURL = teams.TeamsURL
	boundTeams.CallsURL = teams.CallsURL
	return boundTeams.FetchTURN(ctx, bypassCache)
}

func (b *Broker) ExchangeVKRemixSID(ctx context.Context, remixsid string) (string, error) {
	return b.vk.ExchangeRemixSID(ctx, remixsid)
}

func (b *Broker) CreateVKCallHash(ctx context.Context, accountID string) (string, error) {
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
		_ = b.vault.MutateSecret(accountID, func(s *accounts.AccountSecret) {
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
	if !bypassCache {
		b.mu.Lock()
		if cached, ok := b.cache[accountID]; ok && time.Now().Add(20*time.Second).Before(cached.ExpiresAt) {
			b.mu.Unlock()
			return cached, nil
		}
		b.mu.Unlock()
	}

	al := b.accountLock(accountID)
	al.Lock()
	defer al.Unlock()

	if !bypassCache {
		b.mu.Lock()
		if cached, ok := b.cache[accountID]; ok && time.Now().Add(20*time.Second).Before(cached.ExpiresAt) {
			b.mu.Unlock()
			return cached, nil
		}
		b.mu.Unlock()
	}

	sec, err := b.vault.GetSecret(accountID)
	if err != nil {
		return TURNLease{}, err
	}

	saveConv := func(convID string) error {
		return b.vault.MutateSecret(accountID, func(s *accounts.AccountSecret) {
			s.ConversationID = convID
		})
	}
	saveToken := func(newTok string) error {
		return b.vault.MutateSecret(accountID, func(s *accounts.AccountSecret) {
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
		_, _ = b.vault.UpdateStatus(accountID, status, err.Error())
		return TURNLease{}, err
	}

	_, _ = b.vault.UpdateStatus(accountID, accounts.StatusOK, "")
	b.mu.Lock()
	b.cache[accountID] = lease
	b.mu.Unlock()
	return lease, nil
}

// CheckAccount выполняет живую проверку аккаунта без кэша и обновляет его статус в Vault.
func (b *Broker) CheckAccount(ctx context.Context, accountID string) (accounts.AccountMeta, TURNLease, error) {
	lease, err := b.AcquireForAccount(ctx, accountID, true)
	meta, _ := b.vault.GetMeta(accountID)
	return meta, lease, err
}
