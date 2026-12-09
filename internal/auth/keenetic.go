package auth

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/version"
)

const (
	authEndpoint = "/auth"
	httpTimeout  = 10 * time.Second
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	errAuthDisabled       = errors.New("auth disabled")
)

// Authenticator проверяет учётную запись администратора роутера Keenetic.
type Authenticator interface {
	Authenticate(ctx context.Context, login, password string) error
}

// PortResolver возвращает HTTP-порт веб-интерфейса роутера (по умолчанию 80).
type PortResolver func(ctx context.Context) (port int, ok bool)

// KeeneticClient выполняет аутентификацию через локальный /auth роутера Keenetic
// (x-ndw2 на OS 4.x–5.1 и x-ndw4-interactive на OS 5.2+).
type KeeneticClient struct {
	mu           sync.Mutex
	fixedBaseURL string
	cachedAddr   string
	portResolver PortResolver
	httpClient   *http.Client
}

func NewKeeneticClient(portResolver PortResolver) *KeeneticClient {
	return &KeeneticClient{
		portResolver: portResolver,
		httpClient: &http.Client{
			Timeout:   httpTimeout,
			Transport: directRouterTransport(),
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// NewKeeneticClientWithBaseURL используется в тестах и при явном указании URL роутера.
func NewKeeneticClientWithBaseURL(baseURL string) *KeeneticClient {
	c := NewKeeneticClient(nil)
	c.fixedBaseURL = strings.TrimRight(baseURL, "/")
	return c
}

// directRouterTransport отключает HTTP_PROXY/HTTPS_PROXY, чтобы учётные данные
// роутера никогда не уходили во внешний прокси.
func directRouterTransport() http.RoundTripper {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return tr
}

func (c *KeeneticClient) resolveAuthURL(ctx context.Context) string {
	if c.fixedBaseURL != "" {
		return c.fixedBaseURL + authEndpoint
	}
	c.mu.Lock()
	cached := c.cachedAddr
	c.mu.Unlock()
	if cached != "" {
		return "http://" + cached + authEndpoint
	}

	ip := firstInterfaceIPv4("br0")
	port := 80
	portOK := true
	if c.portResolver != nil {
		p, ok := c.portResolver(ctx)
		if ok && p > 0 {
			port = p
		}
		portOK = ok
	}
	resolved := ip != "" && portOK
	if ip == "" {
		ip = "192.168.1.1"
	}
	addr := ip
	if port != 80 {
		addr = fmt.Sprintf("%s:%d", ip, port)
	}
	if resolved {
		c.mu.Lock()
		if c.cachedAddr == "" {
			c.cachedAddr = addr
		}
		c.mu.Unlock()
	}
	return "http://" + addr + authEndpoint
}

func firstInterfaceIPv4(ifaceName string) string {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return ""
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil {
			return v4.String()
		}
	}
	return ""
}

func (c *KeeneticClient) Authenticate(ctx context.Context, login, password string) error {
	authURL := c.resolveAuthURL(ctx)

	challenge, realm, ndw4, cookies, err := c.getChallenge(ctx, authURL)
	if err != nil {
		if errors.Is(err, errAuthDisabled) {
			return nil
		}
		return fmt.Errorf("get challenge from %s: %w", authURL, err)
	}

	// KeeneticOS 5.2.0 отдаёт одновременно x-ndw2-interactive (X-NDM-Challenge/Realm)
	// и x-ndw4-interactive. Сначала пробуем лёгкий x-ndw2; если он отклонён и доступна
	// схема ndw4 (например, у пользователя только Argon2-хеш) — делаем фоллбэк на ndw4
	// со свежей сессией GET /auth.
	if challenge != "" && realm != "" {
		hashed := hashNDW2(login, password, realm, challenge)
		ndw2Err := c.postNDW2(ctx, authURL, login, hashed, cookies)
		if ndw2Err == nil {
			return nil
		}
		if !ndw4 || !errors.Is(ndw2Err, ErrInvalidCredentials) {
			log.Printf("[auth] ndw2 failed for %q via %s: %v", login, authURL, ndw2Err)
			return ndw2Err
		}
		log.Printf("[auth] ndw2 rejected %q on dual-scheme router, falling back to ndw4", login)
		_, _, _, freshCookies, cerr := c.getChallenge(ctx, authURL)
		if cerr != nil {
			if errors.Is(cerr, errAuthDisabled) {
				return nil
			}
			return ndw2Err
		}
		return c.authenticateNDW4(ctx, authURL, login, password, freshCookies)
	}

	if ndw4 {
		return c.authenticateNDW4(ctx, authURL, login, password, cookies)
	}
	return fmt.Errorf("get challenge from %s: missing challenge or realm headers", authURL)
}

func (c *KeeneticClient) getChallenge(ctx context.Context, authURL string) (challenge, realm string, ndw4 bool, cookies []*http.Cookie, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, authURL, nil)
	if err != nil {
		return "", "", false, nil, err
	}
	req.Header.Set("User-Agent", version.UserAgent())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", "", false, nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		return "", "", false, nil, errAuthDisabled
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return "", "", false, nil, fmt.Errorf("unexpected status: %d", resp.StatusCode)
	}

	challenge = strings.TrimSpace(resp.Header.Get("X-NDM-Challenge"))
	realm = strings.TrimSpace(resp.Header.Get("X-NDM-Realm"))
	for _, v := range resp.Header.Values("WWW-Authenticate") {
		scheme, _, _ := strings.Cut(strings.TrimSpace(v), " ")
		if strings.EqualFold(scheme, "x-ndw4-interactive") {
			ndw4 = true
		}
	}
	return challenge, realm, ndw4, resp.Cookies(), nil
}

// hashNDW2: sha256(challenge + hex(md5(login + ":" + realm + ":" + password)))
func hashNDW2(login, password, realm, challenge string) string {
	md5Sum := md5.Sum([]byte(login + ":" + realm + ":" + password))
	shaSum := sha256.Sum256([]byte(challenge + hex.EncodeToString(md5Sum[:])))
	return hex.EncodeToString(shaSum[:])
}

func (c *KeeneticClient) postNDW2(ctx context.Context, authURL, login, hashedPassword string, cookies []*http.Cookie) error {
	payload, err := json.Marshal(map[string]string{
		"login":    login,
		"password": hashedPassword,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	for _, ck := range cookies {
		req.AddCookie(ck)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("post auth failed: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized:
		return ErrInvalidCredentials
	default:
		return fmt.Errorf("unexpected auth status: %d", resp.StatusCode)
	}
}
