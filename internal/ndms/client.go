package ndms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/version"
)

const (
	DefaultBaseURL = "http://127.0.0.1:79/rci"
	defaultCap     = 16
	rciTimeout     = 30 * time.Second
)

type ClientOptions struct {
	BaseURL    string
	SCGISocket string
	TokenFile  string
	MaxConc    int
}

// Client обеспечивает доступ к NDMS RCI (HTTP -> SCGI 5.01.C.9 -> X-NDMA-TKN 5.02+)
// с семафором конкурентности и рекурсивной проверкой ошибок внутри HTTP 200.
type Client struct {
	baseURL      string
	scgiSocket   string
	tokenFile    string
	mintToken    func(context.Context) (string, error)
	tokenReadErr error
	httpClient   *http.Client
	sem          chan struct{}

	mu           sync.Mutex
	useSCGI      bool
	token        string
	lastTokRegen time.Time
	info         RouterInfo
	infoLoaded   bool
	keendns      keendnsCache
}

func NewClient(opts ClientOptions) *Client {
	if opts.BaseURL == "" {
		opts.BaseURL = DefaultBaseURL
	}
	if opts.SCGISocket == "" {
		opts.SCGISocket = DefaultSCGISocket
	}
	if opts.MaxConc <= 0 {
		opts.MaxConc = defaultCap
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.MaxIdleConns = 32
	tr.MaxIdleConnsPerHost = 24
	tr.IdleConnTimeout = 90 * time.Second

	tok, readErr := readRCIToken(opts.TokenFile)
	return &Client{
		token: tok, tokenReadErr: readErr, mintToken: mintTokenViaNDMC,
		baseURL:    strings.TrimRight(opts.BaseURL, "/"),
		scgiSocket: opts.SCGISocket,
		tokenFile:  opts.TokenFile,
		httpClient: &http.Client{Timeout: rciTimeout, Transport: tr},
		sem:        make(chan struct{}, opts.MaxConc),
	}
}

// DetectRouter определяет версию KeeneticOS и модель роутера по 3 каналам:
// 1) /bin/ndmc -c "show version", 2) GET /show/version, 3) /etc/components.xml.
func (c *Client) DetectRouter(ctx context.Context) RouterInfo {
	var info RouterInfo

	// Канал 1: ndmc (позволяет узнать >= 5.02 до первого HTTP-запроса).
	if raw, err := runNDMCVersion(ctx); err == nil {
		info = ParseNDMCVersion(raw)
	}

	// Канал 2: RCI /show/version (уточняет модель, архитектуру и проверяет транспорт).
	var verResp struct {
		Release string `json:"release"`
		Model   string `json:"model"`
		HwID    string `json:"hw_id"`
		Arch    string `json:"arch"`
		NDW     struct {
			Components string `json:"components"`
		} `json:"ndw"`
	}
	if err := c.Get(ctx, "/show/version", &verResp); err == nil && verResp.Release != "" {
		info.Release = verResp.Release
		if verResp.Model != "" {
			info.DisplayModel = verResp.Model
		}
		if verResp.HwID != "" {
			info.Model = verResp.HwID
		} else if verResp.Model != "" {
			info.Model = verResp.Model
		}
		if verResp.Arch != "" {
			info.Arch = verResp.Arch
		}
		if comps := parseComponentCSV(verResp.NDW.Components); len(comps) > 0 {
			info.Components = comps
		}
		var sysResp struct {
			Description string `json:"description"`
		}
		if err := c.Get(ctx, "/show/system", &sysResp); err == nil {
			if desc := strings.TrimSpace(sysResp.Description); desc != "" {
				info.DisplayModel = desc
			}
		}
		fillVersionFlags(&info)
		info.TransportMode = c.TransportMode()
	} else {
		// Канал 3: /etc/components.xml fallback.
		if info.Release == "" {
			if raw, rerr := os.ReadFile("/etc/components.xml"); rerr == nil {
				if parsed, perr := ParseComponentsXML(raw); perr == nil {
					info = parsed
				}
			}
		}
		info.TransportMode = "unavailable"
	}

	c.mu.Lock()
	c.info = info
	c.infoLoaded = true
	c.mu.Unlock()
	return info
}

func (c *Client) CachedInfo() (RouterInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info, c.infoLoaded
}

func (c *Client) TransportMode() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.useSCGI {
		return "scgi"
	}
	if c.token != "" {
		return "token"
	}
	return "http"
}

func (c *Client) acquire(ctx context.Context) error {
	select {
	case c.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) release() { <-c.sem }

func (c *Client) Get(ctx context.Context, rciPath string, dst any) error {
	raw, err := c.do(ctx, http.MethodGet, rciPath, nil)
	if err != nil {
		return err
	}
	if err := checkRCIError(raw); err != nil {
		return err
	}
	if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("decode rci %s: %w", rciPath, err)
		}
	}
	return nil
}

func (c *Client) Post(ctx context.Context, payload any, dst any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return err
	}
	raw, err := c.do(ctx, http.MethodPost, "/", buf.Bytes())
	if err != nil {
		return err
	}
	if err := checkRCIError(raw); err != nil {
		return err
	}
	if dst != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("decode rci post: %w", err)
		}
	}
	return nil
}

// SaveConfig сохраняет конфигурацию NDMS на флеш (строго {"system":{"configuration":{"save":{}}}}).
func (c *Client) SaveConfig(ctx context.Context) error {
	return c.Post(ctx, map[string]any{
		"system": map[string]any{
			"configuration": map[string]any{
				"save": map[string]any{},
			},
		},
	}, nil)
}

func (c *Client) do(ctx context.Context, method, rciPath string, body []byte) ([]byte, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}
	defer c.release()

	c.mu.Lock()
	useSCGI := c.useSCGI
	tok := c.token
	c.mu.Unlock()

	ct := ""
	if len(body) > 0 {
		ct = "application/json"
	}

	if useSCGI {
		status, respBody, err := doSCGI(ctx, c.scgiSocket, method, rciPath, ct, body, version.UserAgent())
		if err != nil {
			return nil, err
		}
		if status >= 400 {
			return nil, fmt.Errorf("rci scgi status %d: %s", status, strings.TrimSpace(string(respBody)))
		}
		return respBody, nil
	}

	status, xDetail, respBody, err := c.doHTTP(ctx, method, rciPath, ct, body, tok)
	if err != nil {
		return nil, err
	}

	// KeeneticOS 5.01.C.9: 403 + X-Detail 0x1867 -> переключаемся на SCGI.
	if status == http.StatusForbidden && strings.Contains(xDetail, "0x1867") {
		c.mu.Lock()
		c.useSCGI = true
		c.mu.Unlock()
		scStatus, scBody, scErr := doSCGI(ctx, c.scgiSocket, method, rciPath, ct, body, version.UserAgent())
		if scErr != nil {
			return nil, scErr
		}
		if scStatus >= 400 {
			return nil, fmt.Errorf("rci scgi status %d", scStatus)
		}
		return scBody, nil
	}

	// KeeneticOS 5.02+: 401/403 + X-Detail 0x2312 / 0x1218 -> перевыпускаем X-NDMA-TKN.
	if (status == http.StatusUnauthorized || status == http.StatusForbidden) &&
		(strings.Contains(xDetail, "0x2312") || strings.Contains(xDetail, "0x1218")) {
		newTok, regenErr := c.tryRegenToken(ctx, tok)
		if regenErr != nil {
			return nil, fmt.Errorf("rci http status %d (X-Detail=%s): %w", status, xDetail, regenErr)
		}
		status, xDetail, respBody, err = c.doHTTP(ctx, method, rciPath, ct, body, newTok)
		if err != nil {
			return nil, err
		}
	}

	if status >= 400 {
		return nil, fmt.Errorf("rci http status %d (X-Detail=%s): %s", status, xDetail, strings.TrimSpace(string(respBody)))
	}
	return respBody, nil
}

func (c *Client) tryRegenToken(ctx context.Context, rejected string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != rejected {
		return c.token, nil
	}
	if c.tokenReadErr != nil {
		return "", c.tokenReadErr
	}
	if c.tokenFile == "" {
		return "", errors.New("rci token file not configured")
	}
	if !c.lastTokRegen.IsZero() && time.Since(c.lastTokRegen) < tokenRegenWindow {
		return "", errors.New("rci token renewal rate limited")
	}
	c.lastTokRegen = time.Now()
	tok, err := c.mintToken(ctx)
	if err != nil {
		return "", err
	}
	c.token = tok
	if err := saveRCIToken(c.tokenFile, tok); err != nil {
		log.Printf("[ndms] Не удалось сохранить токен доступа на диск: %v", err)
	}
	return tok, nil
}

func (c *Client) doHTTP(ctx context.Context, method, rciPath, contentType string, body []byte, token string) (int, string, []byte, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+rciPath, bodyReader)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set(rciTokenHeader, token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxRCIResponseBytes))
	if err != nil {
		return resp.StatusCode, resp.Header.Get("X-Detail"), nil, err
	}
	return resp.StatusCode, resp.Header.Get("X-Detail"), respBody, nil
}

// RCIError описывает логическую ошибку NDMS, возвращённую внутри HTTP 200 JSON.
type RCIError struct {
	Message string
}

func (e *RCIError) Error() string { return "ndms rci error: " + e.Message }

const maxRCIResponseBytes = 4 << 20

// checkRCIError рекурсивно обходит JSON-ответ NDMS в поиске "status": "error".
// Быстрый byte-scan исключает двойной json.Unmarshal на 99% успешных ответов.
func checkRCIError(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil
	}
	if !containsFoldASCII(trimmed, `"error"`) {
		return nil
	}
	var v any
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return nil
	}
	if msg := findNestedError(v); msg != "" {
		return &RCIError{Message: msg}
	}
	return nil
}

// containsFoldASCII проверяет наличие ASCII-подстроки needle (в нижнем регистре) без аллокаций.
func containsFoldASCII(haystack []byte, needle string) bool {
	n := len(needle)
	if n == 0 || len(haystack) < n {
		return false
	}
	for i := 0; i <= len(haystack)-n; i++ {
		match := true
		for j := 0; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func findNestedError(v any) string {
	switch node := v.(type) {
	case map[string]any:
		if st, ok := node["status"].(string); ok && strings.EqualFold(st, "error") {
			if msg, ok := node["message"].(string); ok && msg != "" {
				return msg
			}
			return "unknown error"
		}
		for _, child := range node {
			if msg := findNestedError(child); msg != "" {
				return msg
			}
		}
	case []any:
		for _, item := range node {
			if msg := findNestedError(item); msg != "" {
				return msg
			}
		}
	}
	return ""
}

func IsToleratedDeleteError(err error) bool {
	var rciErr *RCIError
	if !errors.As(err, &rciErr) {
		return false
	}
	msg := strings.ToLower(rciErr.Message)
	for _, sub := range []string{
		"unable to find interface",
		"no such interface",
		"unknown interface",
		"no input",
		"argument parse error",
		"a duplicate was found",
	} {
		if strings.Contains(msg, sub) {
			return true
		}
	}
	return false
}

func runNDMCVersion(ctx context.Context) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, ndmcBin, "-c", "show version").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
