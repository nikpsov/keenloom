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

	mu    sync.Mutex
	cache map[string]TURNLease
}

func NewBroker(vault *accounts.Vault, vk *VKClient, max *MAXClient) *Broker {
	if vk == nil {
		vk = NewVKClient(nil)
	}
	if max == nil {
		max = NewMAXClient(nil)
	}
	return &Broker{
		vault: vault,
		vk:    vk,
		max:   max,
		teams: NewVKTeamsClient(nil),
		cache: make(map[string]TURNLease),
	}
}

// AcquireVKTeams получает TURN-лиз анонимно через гостевой звонок VK Teams (без аккаунта VK).
func (b *Broker) AcquireVKTeams(ctx context.Context, bypassCache bool) (TURNLease, error) {
	if b.teams == nil {
		b.teams = NewVKTeamsClient(nil)
	}
	return b.teams.FetchTURN(ctx, bypassCache)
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
func (b *Broker) AcquireForAccount(ctx context.Context, accountID string, bypassCache bool) (TURNLease, error) {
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

	var lease TURNLease
	switch sec.Transport {
	case "vk":
		lease, err = b.vk.FetchTURN(ctx, sec, saveToken, saveConv)
	case "web", "app":
		lease, err = b.max.FetchTURN(ctx, sec, saveToken, saveConv)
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
