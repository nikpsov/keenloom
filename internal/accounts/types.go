package accounts

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	ProviderVK  = "vk"
	ProviderMAX = "max"

	StatusOK        = "ok"
	StatusExpired   = "expired"
	StatusError     = "error"
	StatusUnchecked = "unchecked"
)

var (
	idRegex      = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`)
	groupIDRegex = regexp.MustCompile(`^-?[0-9]{1,63}$`)
)

// AccountMeta хранится в открытом index.json и отдаётся в UI (без секретов).
type AccountMeta struct {
	Alternate   bool      `json:"alternate,omitempty"` // активный файл секрета при двухфазной замене
	generation  uint64    // только для текущего процесса
	ID          string    `json:"id"`
	Provider    string    `json:"provider"` // "vk" | "max"
	Label       string    `json:"label"`
	Status      string    `json:"status"` // "ok" | "expired" | "error" | "unchecked"
	LastError   string    `json:"lastError,omitempty"`
	LastChecked time.Time `json:"lastChecked,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// AccountSecret шифруется AES-256-GCM в accounts/<id>.enc (совместим с mrtt --provider-import).
type AccountSecret struct {
	Transport      string         `json:"transport"` // "vk" | "web" | "app"
	Token          string         `json:"token"`
	Cookies        string         `json:"cookies,omitempty"`
	DeviceID       string         `json:"device_id"`
	GroupID        string         `json:"group_id,omitempty"`
	ConversationID string         `json:"conversation_id,omitempty"`
	UserAgent      map[string]any `json:"user_agent,omitempty"`
}

func (s *AccountSecret) NormalizeAndValidate() (provider string, err error) {
	s.Transport = strings.ToLower(strings.TrimSpace(s.Transport))
	s.Token = strings.TrimSpace(s.Token)
	s.Cookies = strings.TrimSpace(s.Cookies)
	s.DeviceID = strings.TrimSpace(s.DeviceID)
	s.GroupID = strings.TrimSpace(s.GroupID)
	s.ConversationID = strings.TrimSpace(s.ConversationID)

	if s.Token == "" {
		return "", errors.New("отсутствует токен аккаунта")
	}

	switch s.Transport {
	case "", "vk":
		s.Transport = "vk"
		if s.DeviceID == "" {
			s.DeviceID = NewUUIDv4()
		}
		return ProviderVK, nil
	case "web", "app":
		if s.DeviceID == "" {
			return "", errors.New("для MAX требуется device_id")
		}
		if s.GroupID == "" && s.ConversationID == "" {
			return "", errors.New("для MAX требуется group_id (открытый групповой чат)")
		}
		if s.GroupID != "" && !groupIDRegex.MatchString(s.GroupID) {
			return "", errors.New("некорректный group_id для MAX")
		}
		return ProviderMAX, nil
	default:
		return "", fmt.Errorf("неизвестный transport аккаунта: %q", s.Transport)
	}
}

func NewUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
