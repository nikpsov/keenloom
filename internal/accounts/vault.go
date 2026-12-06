package accounts

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const aadPrefix = "keenloom-account-v1:"

var ErrNotFound = errors.New("аккаунт не найден")

// Vault хранит аккаунты VK/MAX: метаданные в index.json, секреты в <id>.enc (AES-256-GCM).
type Vault struct {
	mu      sync.RWMutex
	dir     string
	keyFile string
	key     []byte
	meta    map[string]AccountMeta
}

func NewVault(accountsDir, keyFile string) (*Vault, error) {
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir accounts: %w", err)
	}
	key, err := loadOrCreateKey(keyFile)
	if err != nil {
		return nil, err
	}
	v := &Vault{
		dir:     accountsDir,
		keyFile: keyFile,
		key:     key,
		meta:    make(map[string]AccountMeta),
	}
	if err := v.loadIndex(); err != nil {
		return nil, err
	}
	return v, nil
}

func loadOrCreateKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil {
		decoded, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if derr == nil && len(decoded) == 32 {
			return decoded, nil
		}
		return nil, fmt.Errorf("corrupted vault key at %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(key) + "\n"
	if err := config.WriteFileAtomic(path, []byte(enc), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func (v *Vault) indexPath() string { return filepath.Join(v.dir, "index.json") }
func (v *Vault) encPath(id string) string {
	return filepath.Join(v.dir, id+".enc")
}

func (v *Vault) loadIndex() error {
	raw, err := os.ReadFile(v.indexPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var list []AccountMeta
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("parse accounts index: %w", err)
	}
	for _, m := range list {
		v.meta[m.ID] = m
	}
	return nil
}

func (v *Vault) saveIndexLocked() error {
	list := make([]AccountMeta, 0, len(v.meta))
	for _, m := range v.meta {
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.Before(list[j].CreatedAt) })
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(v.indexPath(), append(raw, '\n'), 0o600)
}

func (v *Vault) encrypt(id string, secret AccountSecret) ([]byte, error) {
	plain, err := json.Marshal(secret)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(v.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, []byte(aadPrefix+id)), nil
}

func (v *Vault) decrypt(id string, blob []byte) (AccountSecret, error) {
	block, err := aes.NewCipher(v.key)
	if err != nil {
		return AccountSecret{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return AccountSecret{}, err
	}
	ns := gcm.NonceSize()
	if len(blob) < ns+gcm.Overhead() {
		return AccountSecret{}, errors.New("corrupted encrypted account")
	}
	plain, err := gcm.Open(nil, blob[:ns], blob[ns:], []byte(aadPrefix+id))
	if err != nil {
		return AccountSecret{}, fmt.Errorf("decrypt account %s: %w", id, err)
	}
	var secret AccountSecret
	if err := json.Unmarshal(plain, &secret); err != nil {
		return AccountSecret{}, err
	}
	return secret, nil
}

func (v *Vault) List() []AccountMeta {
	v.mu.RLock()
	defer v.mu.RUnlock()
	out := make([]AccountMeta, 0, len(v.meta))
	for _, m := range v.meta {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (v *Vault) GetMeta(id string) (AccountMeta, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	m, ok := v.meta[id]
	return m, ok
}

func (v *Vault) GetSecret(id string) (AccountSecret, error) {
	v.mu.RLock()
	_, ok := v.meta[id]
	v.mu.RUnlock()
	if !ok {
		return AccountSecret{}, ErrNotFound
	}
	blob, err := os.ReadFile(v.encPath(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AccountSecret{}, ErrNotFound
		}
		return AccountSecret{}, err
	}
	return v.decrypt(id, blob)
}

// Save создаёт новый аккаунт (если id == "") или перезаписывает существующий под тем же ID.
func (v *Vault) Save(id, label string, secret AccountSecret) (AccountMeta, error) {
	provider, err := secret.NormalizeAndValidate()
	if err != nil {
		return AccountMeta{}, err
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	id = strings.TrimSpace(id)
	if id == "" {
		id = v.nextIDLocked(provider)
	} else if !idRegex.MatchString(id) {
		return AccountMeta{}, fmt.Errorf("некорректный ID аккаунта: %q", id)
	}

	blob, err := v.encrypt(id, secret)
	if err != nil {
		return AccountMeta{}, err
	}
	if err := config.WriteFileAtomic(v.encPath(id), blob, 0o600); err != nil {
		return AccountMeta{}, err
	}

	now := time.Now()
	prev, existed := v.meta[id]
	label = strings.TrimSpace(label)
	if label == "" {
		if existed && prev.Label != "" {
			label = prev.Label
		} else {
			label = strings.ToUpper(provider) + " (" + id + ")"
		}
	}
	createdAt := now
	if existed && !prev.CreatedAt.IsZero() {
		createdAt = prev.CreatedAt
	}
	meta := AccountMeta{
		ID:        id,
		Provider:  provider,
		Label:     label,
		Status:    StatusUnchecked,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	v.meta[id] = meta
	if err := v.saveIndexLocked(); err != nil {
		return AccountMeta{}, err
	}
	return meta, nil
}

// MutateSecret обновляет зашифрованный секрет (например, при ротации MAX-токена или сохранении conversation_id).
func (v *Vault) MutateSecret(id string, fn func(*AccountSecret)) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.meta[id]; !ok {
		return ErrNotFound
	}
	blob, err := os.ReadFile(v.encPath(id))
	if err != nil {
		return err
	}
	secret, err := v.decrypt(id, blob)
	if err != nil {
		return err
	}
	fn(&secret)
	nextBlob, err := v.encrypt(id, secret)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(v.encPath(id), nextBlob, 0o600)
}

func (v *Vault) UpdateStatus(id, status, lastErr string) (AccountMeta, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, ok := v.meta[id]
	if !ok {
		return AccountMeta{}, ErrNotFound
	}
	m.Status = status
	m.LastError = lastErr
	m.LastChecked = time.Now()
	m.UpdatedAt = m.LastChecked
	v.meta[id] = m
	if err := v.saveIndexLocked(); err != nil {
		return AccountMeta{}, err
	}
	return m, nil
}

func (v *Vault) Rename(id, label string) (AccountMeta, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	m, ok := v.meta[id]
	if !ok {
		return AccountMeta{}, ErrNotFound
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return AccountMeta{}, errors.New("метка не может быть пустой")
	}
	m.Label = label
	m.UpdatedAt = time.Now()
	v.meta[id] = m
	if err := v.saveIndexLocked(); err != nil {
		return AccountMeta{}, err
	}
	return m, nil
}

func (v *Vault) Delete(id string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.meta[id]; !ok {
		return ErrNotFound
	}
	delete(v.meta, id)
	_ = os.Remove(v.encPath(id))
	return v.saveIndexLocked()
}

func (v *Vault) nextIDLocked(provider string) string {
	for i := 1; i < 10000; i++ {
		cand := fmt.Sprintf("%s-%d", provider, i)
		if _, exists := v.meta[cand]; !exists {
			return cand
		}
	}
	return provider + "-" + NewUUIDv4()[:8]
}
