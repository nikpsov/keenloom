package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log"
	"net/http"

	"golang.org/x/crypto/argon2"

	"github.com/nikpsov/keenloom/internal/version"
)

const (
	ndw4ClientKeyLabel = "NDW4 Interactive Client Key"
	ndw4ServerKeyLabel = "NDW4 Interactive Server Key"
	ndw4DataHeader     = "X-NDM-Data"
)

var errNDW4NoData = errors.New("401 without " + ndw4DataHeader)

type ndw4Params struct {
	Salt    string `json:"salt"`
	Nonce   string `json:"nonce"`
	Iter    uint32 `json:"iter"`
	Memcost uint32 `json:"memcost"`
}

// authenticateNDW4 реализует 3-фазный SCRAM-подобный обмен x-ndw4-interactive
// (Argon2id + HMAC-SHA3-512), используемый в KeeneticOS 5.2+.
func (c *KeeneticClient) authenticateNDW4(ctx context.Context, authURL, login, password string, cookies []*http.Cookie) error {
	cnonce := make([]byte, 16)
	if _, err := rand.Read(cnonce); err != nil {
		return fmt.Errorf("ndw4 cnonce: %w", err)
	}
	cnonceB64 := base64.StdEncoding.EncodeToString(cnonce)

	var p ndw4Params
	var err error
	cookies, err = c.ndw4Post(ctx, authURL, cookies, map[string]string{
		"login": login,
		"nonce": cnonceB64,
	}, &p)
	if errors.Is(err, errNDW4NoData) {
		log.Printf("[auth] ndw4 phase 1: 401 without %s for %q", ndw4DataHeader, login)
		return ErrInvalidCredentials
	}
	if err != nil {
		return fmt.Errorf("ndw4 phase 1: %w", err)
	}
	salt, err := base64.StdEncoding.DecodeString(p.Salt)
	if err != nil || len(salt) == 0 || p.Nonce == "" || p.Iter == 0 || p.Memcost == 0 {
		return errors.New("ndw4 phase 1: malformed params")
	}

	key := argon2.IDKey([]byte(password), salt, p.Iter, p.Memcost, 1, 64)
	clientKey := hmacSHA3_512(key, ndw4ClientKeyLabel)
	storedKey := sha3.Sum512(clientKey)
	serverKey := hmacSHA3_512(key, ndw4ServerKeyLabel)

	authMsg := fmt.Sprintf(
		"login1=%s,nonce1=%s;iter2=%d,memcost2=%d,nonce2=%s,salt2=%s;login3=%s,nonce3=%s",
		login, cnonceB64, p.Iter, p.Memcost, p.Nonce, p.Salt, login, p.Nonce,
	)
	proof := xorBytes(clientKey, hmacSHA3_512(storedKey[:], authMsg))

	var sig struct {
		Signature string `json:"signature"`
	}
	cookies, err = c.ndw4Post(ctx, authURL, cookies, map[string]string{
		"login": login,
		"nonce": p.Nonce,
		"proof": base64.StdEncoding.EncodeToString(proof),
	}, &sig)
	if errors.Is(err, errNDW4NoData) {
		log.Printf("[auth] ndw4 phase 2: 401 without %s for %q", ndw4DataHeader, login)
		return ErrInvalidCredentials
	}
	if err != nil {
		return fmt.Errorf("ndw4 phase 2: %w", err)
	}

	gotSig, err := base64.StdEncoding.DecodeString(sig.Signature)
	if err != nil || !hmac.Equal(gotSig, hmacSHA3_512(serverKey, authMsg)) {
		log.Printf("[auth] ndw4 phase 2: server signature mismatch for %q", login)
		return ErrInvalidCredentials
	}

	sigProof := xorBytes(clientKey, hmacSHA3_512(storedKey[:], authMsg+";signature4="+sig.Signature))
	if _, err := c.ndw4Post(ctx, authURL, cookies, map[string]string{
		"login":           login,
		"nonce":           p.Nonce,
		"signature-proof": base64.StdEncoding.EncodeToString(sigProof),
	}, nil); err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			log.Printf("[auth] ndw4 phase 3: 401 rejected for %q", login)
			return ErrInvalidCredentials
		}
		return fmt.Errorf("ndw4 phase 3: %w", err)
	}
	return nil
}

func mergeCookies(cur, incoming []*http.Cookie) []*http.Cookie {
	if len(incoming) == 0 {
		return cur
	}
	byName := make(map[string]*http.Cookie, len(cur)+len(incoming))
	order := make([]string, 0, len(cur)+len(incoming))
	for _, ck := range cur {
		if _, ok := byName[ck.Name]; !ok {
			order = append(order, ck.Name)
		}
		byName[ck.Name] = ck
	}
	for _, ck := range incoming {
		if _, ok := byName[ck.Name]; !ok {
			order = append(order, ck.Name)
		}
		byName[ck.Name] = ck
	}
	out := make([]*http.Cookie, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}

func (c *KeeneticClient) ndw4Post(ctx context.Context, authURL string, cookies []*http.Cookie, body map[string]string, dst any) ([]*http.Cookie, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return cookies, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL, bytes.NewReader(payload))
	if err != nil {
		return cookies, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	for _, ck := range cookies {
		req.AddCookie(ck)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return cookies, err
	}
	defer resp.Body.Close()

	nextCookies := mergeCookies(cookies, resp.Cookies())

	if dst == nil {
		switch resp.StatusCode {
		case http.StatusOK:
			return nextCookies, nil
		case http.StatusUnauthorized:
			return nextCookies, ErrInvalidCredentials
		default:
			return nextCookies, fmt.Errorf("unexpected status: %d", resp.StatusCode)
		}
	}

	if resp.StatusCode != http.StatusUnauthorized {
		return nextCookies, fmt.Errorf("unexpected status: %d", resp.StatusCode)
	}
	hdr := resp.Header.Get(ndw4DataHeader)
	if hdr == "" {
		return nextCookies, errNDW4NoData
	}
	raw, err := base64.StdEncoding.DecodeString(hdr)
	if err != nil {
		return nextCookies, fmt.Errorf("decode %s: %w", ndw4DataHeader, err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return nextCookies, fmt.Errorf("unmarshal %s: %w", ndw4DataHeader, err)
	}
	return nextCookies, nil
}

func hmacSHA3_512(key []byte, msg string) []byte {
	m := hmac.New(func() hash.Hash { return sha3.New512() }, key)
	_, _ = m.Write([]byte(msg))
	return m.Sum(nil)
}

func xorBytes(a, b []byte) []byte {
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return out
}
