package accounts

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

// Vault хранит метаданные VK/MAX в index.json, секреты в <id>.enc или <id>.alt.enc.
// Формат <id>.enc: [12B nonce][ciphertext + 16B GCM tag] с AAD "keenloom-account-v1:<id>".
type Vault struct {
	mu       sync.RWMutex
	dir      string
	keyFile  string
	key      []byte
	aead     cipher.AEAD
	meta     map[string]AccountMeta
	sequence uint64
}

func NewVault(accountsDir, keyFile string) (*Vault, error) {
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir accounts: %w", err)
	}
	key, err := loadOrCreateKey(keyFile)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("aes gcm: %w", err)
	}
	v := &Vault{
		dir:     accountsDir,
		keyFile: keyFile,
		key:     key,
		aead:    gcm,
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
	return v.slot(id, v.meta[id].Alternate)
}

func (v *Vault) slot(id string, alternate bool) string {
	if alternate {
		return filepath.Join(v.dir, id+".alt.enc")
	}
	return filepath.Join(v.dir, id+".enc")
}

func (v *Vault) removeSlot(id string, alternate bool) {
	if err := os.Remove(v.slot(id, alternate)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("[vault] не удалось удалить старый файл %s: %v", id, err)
	}
}

// Generation меняется при замене аккаунта, включая повторное использование ID.
func (v *Vault) Generation(id string) uint64 {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return v.meta[id].generation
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
		if !idRegex.MatchString(m.ID) {
			return fmt.Errorf("некорректный ID аккаунта %q", m.ID)
		}
		v.sequence++
		m.generation = v.sequence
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

// encrypt кодирует секрет в [12B nonce][ciphertext+16B GCM tag] с AAD "keenloom-account-v1:<id>".
func (v *Vault) encrypt(id string, secret AccountSecret) ([]byte, error) {
	plain, err := json.Marshal(secret)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return v.aead.Seal(nonce, nonce, plain, []byte(aadPrefix+id)), nil
}

// decrypt расшифровывает <id>.enc, проверяя AAD "keenloom-account-v1:<id>".
func (v *Vault) decrypt(id string, blob []byte) (AccountSecret, error) {
	ns := v.aead.NonceSize()
	if len(blob) < ns+v.aead.Overhead() {
		return AccountSecret{}, errors.New("corrupted encrypted account")
	}
	plain, err := v.aead.Open(nil, blob[:ns], blob[ns:], []byte(aadPrefix+id))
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
	defer v.mu.RUnlock()
	_, ok := v.meta[id]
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
	prev, existed := v.meta[id]
	alternate := existed && !prev.Alternate
	if err := config.WriteFileAtomic(v.slot(id, alternate), blob, 0o600); err != nil {
		return AccountMeta{}, err
	}

	now := time.Now()
	v.sequence++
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
		Alternate: alternate, generation: v.sequence,
		ID:        id,
		Provider:  provider,
		Label:     label,
		Status:    StatusUnchecked,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}
	v.meta[id] = meta
	if err := v.saveIndexLocked(); err != nil {
		if errors.Is(err, config.ErrDirectorySync) {
			// Новый индекс уже виден читателям. Сохраняем обе версии секрета.
			return meta, err
		}
		v.removeSlot(id, alternate)
		if existed {
			v.meta[id] = prev
		} else {
			delete(v.meta, id)
		}
		return AccountMeta{}, err
	}
	if existed {
		v.removeSlot(id, prev.Alternate)
	}
	return meta, nil
}

// MutateSecret обновляет зашифрованный секрет (например, при ротации MAX-токена или сохранении conversation_id).
func (v *Vault) MutateSecret(id string, fn func(*AccountSecret)) error {
	return v.MutateCurrent(id, v.Generation(id), fn)
}

func (v *Vault) MutateCurrent(id string, generation uint64, fn func(*AccountSecret)) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if current, ok := v.meta[id]; !ok || current.generation != generation {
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

// UpdateStatus обновляет статус проверки аккаунта.
// Не пишет index.json на flash, если Status и LastError не изменились (защита flash при частых TURN-обновлениях).
func (v *Vault) UpdateStatus(id, status, lastErr string) (AccountMeta, error) {
	return v.UpdateCurrentStatus(id, v.Generation(id), status, lastErr)
}

func (v *Vault) UpdateCurrentStatus(id string, generation uint64, status, lastErr string) (AccountMeta, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	prev, ok := v.meta[id]
	if !ok || prev.generation != generation {
		return AccountMeta{}, ErrNotFound
	}
	changed := prev.Status != status || prev.LastError != lastErr
	m := prev
	m.Status = status
	m.LastError = lastErr
	m.LastChecked = time.Now()
	if changed {
		m.UpdatedAt = m.LastChecked
	}
	v.meta[id] = m
	if changed {
		if err := v.saveIndexLocked(); err != nil {
			v.meta[id] = prev
			return AccountMeta{}, err
		}
	}
	return m, nil
}

func (v *Vault) Rename(id, label string) (AccountMeta, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	prev, ok := v.meta[id]
	if !ok {
		return AccountMeta{}, ErrNotFound
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return AccountMeta{}, errors.New("метка не может быть пустой")
	}
	m := prev
	m.Label = label
	m.UpdatedAt = time.Now()
	v.meta[id] = m
	if err := v.saveIndexLocked(); err != nil {
		v.meta[id] = prev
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
	prev := v.meta[id]
	delete(v.meta, id)
	if err := v.saveIndexLocked(); err != nil {
		if !errors.Is(err, config.ErrDirectorySync) {
			v.meta[id] = prev
		}
		return err
	}
	v.removeSlot(id, prev.Alternate)
	return nil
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
