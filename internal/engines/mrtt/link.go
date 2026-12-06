package mrtt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	linkPrefix = "mrtt://"
	cipherSeed = "mrtt-chiper-key"
)

// ServerAccess — поле "sa" внутри ссылки mrtt:// (серверная привязка TURN).
type ServerAccess struct {
	Pin      string `json:"pin"`
	Provider string `json:"prov,omitempty"` // "vk" | "max"
	DNS      string `json:"dns,omitempty"`  // опциональный mdtt домен (только клиент)
	DNSKey   string `json:"dk,omitempty"`   // 32-hex ключ mdtt
	BindPort int    `json:"bp,omitempty"`   // по умолчанию 56002
}

type LinkPayload struct {
	Name       string        `json:"name"`
	Host       string        `json:"host"`
	PeerPort   int           `json:"peerPort"`
	Password   string        `json:"password"`
	ClientPort int           `json:"clientPort"`
	Workers    int           `json:"workers"`
	DiagKey    string        `json:"diagKey,omitempty"`
	SA         *ServerAccess `json:"sa,omitempty"`
}

func mrttKey() []byte {
	sum := sha256.Sum256([]byte(cipherSeed))
	return sum[:]
}

// DeriveBindingGrant вычисляет детерминированный grant-токен MRTT 1.5 из пароля пользователя.
func DeriveBindingGrant(provider, password string) string {
	sum := sha256.Sum256([]byte("mrtt-turn-binding\x00" + provider + "\x00" + password))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func EncodeLink(p LinkPayload) (string, error) {
	if p.Host == "" || p.Password == "" {
		return "", errors.New("mrtt link: host и password обязательны")
	}
	if p.PeerPort == 0 {
		p.PeerPort = 56000
	}
	if p.ClientPort == 0 {
		p.ClientPort = 9000
	}
	if p.Workers == 0 {
		p.Workers = 9
	}
	q := url.Values{
		"v":        {"2"},
		"name":     {p.Name},
		"host":     {p.Host},
		"peer":     {strconv.Itoa(p.PeerPort)},
		"password": {p.Password},
		"client":   {strconv.Itoa(p.ClientPort)},
		"workers":  {strconv.Itoa(p.Workers)},
	}
	if p.DiagKey != "" {
		q.Set("dk", p.DiagKey)
	}
	if p.SA != nil && p.SA.Pin != "" {
		saRaw, err := json.Marshal(p.SA)
		if err != nil {
			return "", err
		}
		q.Set("sa", string(saRaw))
	}

	plain := "connect?" + q.Encode()
	block, err := aes.NewCipher(mrttKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return linkPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func DecodeLink(raw string) (LinkPayload, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, linkPrefix) {
		return LinkPayload{}, errors.New("не ссылка mrtt://")
	}
	enc := strings.TrimPrefix(raw, linkPrefix)
	enc = strings.TrimRight(enc, "=")
	blob, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		blob, err = base64.URLEncoding.DecodeString(strings.TrimPrefix(raw, linkPrefix))
		if err != nil {
			return LinkPayload{}, fmt.Errorf("mrtt base64 decode: %w", err)
		}
	}

	block, err := aes.NewCipher(mrttKey())
	if err != nil {
		return LinkPayload{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return LinkPayload{}, err
	}
	ns := gcm.NonceSize()
	if len(blob) < ns+gcm.Overhead() {
		return LinkPayload{}, errors.New("mrtt ссылка повреждена")
	}
	plain, err := gcm.Open(nil, blob[:ns], blob[ns:], nil)
	if err != nil {
		return LinkPayload{}, fmt.Errorf("mrtt decrypt: %w", err)
	}

	_, qs, found := strings.Cut(string(plain), "?")
	if !found {
		qs = string(plain)
	}
	q, err := url.ParseQuery(qs)
	if err != nil {
		return LinkPayload{}, fmt.Errorf("mrtt query parse: %w", err)
	}

	peerPort, _ := strconv.Atoi(q.Get("peer"))
	if peerPort == 0 {
		peerPort = 56000
	}
	clientPort, _ := strconv.Atoi(q.Get("client"))
	if clientPort == 0 {
		clientPort = 9000
	}
	workers, _ := strconv.Atoi(q.Get("workers"))
	if workers == 0 {
		workers = 9
	}

	out := LinkPayload{
		Name:       q.Get("name"),
		Host:       q.Get("host"),
		PeerPort:   peerPort,
		Password:   q.Get("password"),
		ClientPort: clientPort,
		Workers:    workers,
		DiagKey:    q.Get("dk"),
	}
	if out.Host == "" || out.Password == "" {
		return LinkPayload{}, errors.New("в ссылке mrtt:// отсутствует host или password")
	}
	if saStr := q.Get("sa"); saStr != "" {
		var sa ServerAccess
		if err := json.Unmarshal([]byte(saStr), &sa); err == nil && sa.Pin != "" {
			if sa.BindPort == 0 {
				sa.BindPort = 56002
			}
			out.SA = &sa
		}
	}
	return out, nil
}
