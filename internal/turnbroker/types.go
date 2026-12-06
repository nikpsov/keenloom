package turnbroker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

var (
	ErrAccountExpired = errors.New("токен аккаунта истёк или отклонён провайдером")
	ErrNoTurnCreds    = errors.New("провайдер не вернул TURN-учётные данные")
)

// TURNLease — короткоживущий комплект TURN-кредов (VK/MAX calls.okcdn.ru).
type TURNLease struct {
	Username  string    `json:"u"`
	Password  string    `json:"p"`
	URLs      []string  `json:"urls"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// RendezvousPick детерминированно выбирает аккаунт из пула по ключу (sub/user ID).
func RendezvousPick(key string, accountIDs []string) string {
	if len(accountIDs) == 0 {
		return ""
	}
	bestID := accountIDs[0]
	var bestScore string
	for _, id := range accountIDs {
		sum := sha256.Sum256([]byte(key + "\x00" + id))
		score := hex.EncodeToString(sum[:])
		if bestScore == "" || score > bestScore {
			bestScore = score
			bestID = id
		}
	}
	return bestID
}
