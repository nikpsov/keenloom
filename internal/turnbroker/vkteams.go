package turnbroker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/accounts"
)

const (
	defaultTeamsBaseURL  = "https://u.myteam.vmailru.net"
	defaultTeamsCallsURL = "https://calls.okcdn.ru/fb.do"
	teamsWIMKey          = "ic1zmlWFTdkiTnkL"
	teamsOKAppKey        = "CIAPPDKGDIHBABABA"
	teamsOrigin          = "https://myteam.mail.ru"
	teamsReferer         = "https://myteam.mail.ru/"
	teamsUserAgent       = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	teamsExpiryMargin = 10 * time.Minute
	teamsReuseMaxAge  = 2 * time.Hour
	teamsFallbackTTL  = 9 * time.Minute
	teamsMinInterval  = 1 * time.Second
	teamsRateLockout  = 1 * time.Minute
	teamsBudgetWindow = 10 * time.Minute
	teamsBudgetMax    = 20
)

// VKTeamsClient получает TURN-креды анонимно через гостевые звонки VK Teams (без аккаунта VK).
type VKTeamsClient struct {
	HTTPClient *http.Client
	TeamsURL   string
	CallsURL   string

	*teamsBudget
	cachedLease TURNLease
	cachedAt    time.Time
}

// Один бюджет регистраций на все подключения. У каждого маршрута свой кэш.
type teamsBudget struct {
	mu                      sync.Mutex
	lastMintAt, lockedUntil time.Time
	recentMints             []time.Time
}

func NewVKTeamsClient(httpClient *http.Client) *VKTeamsClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &VKTeamsClient{
		teamsBudget: &teamsBudget{},
		HTTPClient:  httpClient,
		TeamsURL:    defaultTeamsBaseURL,
		CallsURL:    defaultTeamsCallsURL,
	}
}

func (c *VKTeamsClient) teamsBase() string {
	if c.TeamsURL != "" {
		return strings.TrimRight(c.TeamsURL, "/")
	}
	return defaultTeamsBaseURL
}

func (c *VKTeamsClient) callsURL() string {
	if c.CallsURL != "" {
		return c.CallsURL
	}
	return defaultTeamsCallsURL
}

// FetchTURN возвращает действующий TURN-лиз из кэша или создаёт нового гостя VK Teams.
func (c *VKTeamsClient) FetchTURN(ctx context.Context, bypassCache bool) (TURNLease, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	if !bypassCache && c.cachedLease.Username != "" &&
		now.Before(c.cachedLease.ExpiresAt) &&
		now.Sub(c.cachedAt) < teamsReuseMaxAge {
		return c.cachedLease, nil
	}

	if now.Before(c.lockedUntil) {
		waitSec := int(time.Until(c.lockedUntil).Seconds()) + 1
		return TURNLease{}, fmt.Errorf("VK Teams временно ограничен по rate-limit (повторите через %d с)", waitSec)
	}

	// Очищаем скользящее окно бюджета регистраций (20 / 10 мин).
	cutoff := now.Add(-teamsBudgetWindow)
	kept := c.recentMints[:0]
	for _, ts := range c.recentMints {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	c.recentMints = kept
	if len(c.recentMints) >= teamsBudgetMax {
		return TURNLease{}, errors.New("исчерпан локальный лимит регистраций VK Teams (20 за 10 минут)")
	}

	if !c.lastMintAt.IsZero() {
		if delta := time.Since(c.lastMintAt); delta < teamsMinInterval {
			select {
			case <-ctx.Done():
				return TURNLease{}, ctx.Err()
			case <-time.After(teamsMinInterval - delta):
			}
		}
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * time.Second
			select {
			case <-ctx.Done():
				return TURNLease{}, ctx.Err()
			case <-time.After(backoff):
			}
		}
		if len(c.recentMints) >= teamsBudgetMax {
			return TURNLease{}, errors.New("исчерпан локальный лимит регистраций VK Teams (20 за 10 минут)")
		}
		c.lastMintAt = time.Now()
		c.recentMints = append(c.recentMints, c.lastMintAt)
		lease, err := c.mintCredentials(ctx)
		if err == nil {
			c.cachedLease = lease
			c.cachedAt = time.Now()
			return lease, nil
		}
		lastErr = err
		if strings.Contains(strings.ToLower(err.Error()), "rate limit") {
			c.lockedUntil = time.Now().Add(teamsRateLockout)
			return TURNLease{}, err
		}
	}
	return TURNLease{}, lastErr
}

func (c *VKTeamsClient) mintCredentials(ctx context.Context) (TURNLease, error) {
	ts := time.Now().Unix()
	devID := newUUIDv4()
	convID := newUUIDv4()

	// Шаг 1: регистрация одноразового гостя VK Teams.
	guestBody := map[string]any{
		"reqId": fmt.Sprintf("78200-%d", ts),
		"params": map[string]any{
			"name":   randomGuestName(),
			"scopes": []string{"calls/probe"},
		},
	}
	var guestResp struct {
		Status struct {
			Code int    `json:"code"`
			Msg  string `json:"reason"`
		} `json:"status"`
		Results struct {
			Token string `json:"token"`
			SN    string `json:"sn"`
		} `json:"results"`
	}
	if _, err := c.postJSON(ctx, c.teamsBase()+"/api/v149/rapi/auth/guest", guestBody, nil, &guestResp); err != nil {
		return TURNLease{}, fmt.Errorf("VK Teams auth/guest: %w", err)
	}
	if guestResp.Results.Token == "" || guestResp.Results.SN == "" {
		return TURNLease{}, fmt.Errorf("VK Teams auth/guest: пустой токен (code=%d %s)", guestResp.Status.Code, guestResp.Status.Msg)
	}

	// Шаг 2: запуск WIM-сессии -> aimsid.
	wimForm := url.Values{}
	wimForm.Set("ts", strconv.FormatInt(ts, 10))
	wimForm.Set("a", guestResp.Results.Token)
	wimForm.Set("userSn", guestResp.Results.SN)
	wimForm.Set("k", teamsWIMKey)
	wimForm.Set("view", "online")
	wimForm.Set("clientName", "webVKTeams")
	wimForm.Set("language", "en-US")
	wimForm.Set("deviceId", devID)
	wimForm.Set("sessionTimeout", "2592000")
	wimForm.Set("assertCaps", "094613584C7F11D18222444553540000,0946135C4C7F11D18222444553540000")
	wimForm.Set("events", "myInfo,presence,webrtcMsg")

	var wimResp struct {
		Response struct {
			StatusCode int    `json:"statusCode"`
			StatusText string `json:"statusText"`
			Data       struct {
				Aimsid string `json:"aimsid"`
			} `json:"data"`
		} `json:"response"`
	}
	if _, err := c.postForm(ctx, c.teamsBase()+"/api/v149/wim/aim/startSession", wimForm, &wimResp); err != nil {
		return TURNLease{}, fmt.Errorf("VK Teams startSession: %w", err)
	}
	aimsid := wimResp.Response.Data.Aimsid
	if aimsid == "" {
		return TURNLease{}, fmt.Errorf("VK Teams startSession: нет aimsid (status=%d %s)", wimResp.Response.StatusCode, wimResp.Response.StatusText)
	}

	// Шаг 3: получение токена для OK Calls.
	okTokBody := map[string]any{
		"reqId":  fmt.Sprintf("10711-%d", ts),
		"aimsid": aimsid,
	}
	var okTokResp struct {
		Status struct {
			Code int    `json:"code"`
			Msg  string `json:"reason"`
		} `json:"status"`
		Results struct {
			Token string `json:"token"`
		} `json:"results"`
	}
	hdrs := map[string]string{"X-Teams-Aimsid": aimsid}
	if _, err := c.postJSON(ctx, c.teamsBase()+"/api/v149/rapi/okcalls/getAuthToken", okTokBody, hdrs, &okTokResp); err != nil {
		return TURNLease{}, fmt.Errorf("VK Teams okcalls/getAuthToken: %w", err)
	}
	authToken := okTokResp.Results.Token
	if authToken == "" {
		return TURNLease{}, fmt.Errorf("VK Teams okcalls/getAuthToken: пустой authToken (code=%d %s)", okTokResp.Status.Code, okTokResp.Status.Msg)
	}

	// Шаг 4: анонимный вход в calls.okcdn.ru -> session_key.
	sessionData, _ := json.Marshal(map[string]any{
		"version":        3,
		"device_id":      devID,
		"client_version": "1.1",
		"client_type":    "SDK_JS",
		"auth_token":     authToken,
	})
	loginForm := url.Values{}
	loginForm.Set("method", "auth.anonymLogin")
	loginForm.Set("application_key", teamsOKAppKey)
	loginForm.Set("format", "JSON")
	loginForm.Set("session_data", string(sessionData))

	var loginResp struct {
		SessionKey string `json:"session_key"`
		ErrorCode  int    `json:"error_code"`
		ErrorMsg   string `json:"error_msg"`
	}
	if _, err := c.postForm(ctx, c.callsURL(), loginForm, &loginResp); err != nil {
		return TURNLease{}, fmt.Errorf("VK Teams auth.anonymLogin: %w", err)
	}
	if loginResp.SessionKey == "" {
		return TURNLease{}, fmt.Errorf("VK Teams auth.anonymLogin: code=%d %s", loginResp.ErrorCode, loginResp.ErrorMsg)
	}

	// Шаг 5: создание звонка vchat.startConversation -> turn_server.
	startForm := url.Values{}
	startForm.Set("method", "vchat.startConversation")
	startForm.Set("application_key", teamsOKAppKey)
	startForm.Set("format", "JSON")
	startForm.Set("session_key", loginResp.SessionKey)
	startForm.Set("anonymToken", authToken)
	startForm.Set("conversationId", convID)
	startForm.Set("isVideo", "false")
	startForm.Set("protocolVersion", "6")
	startForm.Set("createJoinLink", "true")

	var startResp struct {
		ErrorCode  int    `json:"error_code"`
		ErrorMsg   string `json:"error_msg"`
		TurnServer struct {
			Username   string   `json:"username"`
			Credential string   `json:"credential"`
			URLs       []string `json:"urls"`
		} `json:"turn_server"`
	}
	httpDate, err := c.postForm(ctx, c.callsURL(), startForm, &startResp)
	if err != nil {
		return TURNLease{}, fmt.Errorf("VK Teams vchat.startConversation: %w", err)
	}
	if startResp.ErrorCode != 0 {
		return TURNLease{}, fmt.Errorf("VK Teams vchat.startConversation: code=%d %s", startResp.ErrorCode, startResp.ErrorMsg)
	}
	if startResp.TurnServer.Username == "" || startResp.TurnServer.Credential == "" || len(startResp.TurnServer.URLs) == 0 {
		return TURNLease{}, ErrNoTurnCreds
	}

	expiresAt := parseTeamsExpiry(startResp.TurnServer.Username, httpDate)
	return TURNLease{
		Username:  startResp.TurnServer.Username,
		Password:  startResp.TurnServer.Credential,
		URLs:      startResp.TurnServer.URLs,
		ExpiresAt: expiresAt,
	}, nil
}

func (c *VKTeamsClient) postJSON(ctx context.Context, rawURL string, payload any, extraHeaders map[string]string, dst any) (time.Time, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return time.Time{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", teamsOrigin)
	req.Header.Set("Referer", teamsReferer)
	req.Header.Set("User-Agent", teamsUserAgent)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	return c.doJSON(req, dst)
}

func (c *VKTeamsClient) postForm(ctx context.Context, rawURL string, form url.Values, dst any) (time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", teamsOrigin)
	req.Header.Set("Referer", teamsReferer)
	req.Header.Set("User-Agent", teamsUserAgent)
	return c.doJSON(req, dst)
}

func (c *VKTeamsClient) doJSON(req *http.Request, dst any) (time.Time, error) {
	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()

	var serverTime time.Time
	if dh := resp.Header.Get("Date"); dh != "" {
		if parsed, pErr := http.ParseTime(dh); pErr == nil {
			serverTime = parsed
		}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return serverTime, err
	}
	if resp.StatusCode >= 400 {
		return serverTime, fmt.Errorf("HTTP %d (%s)", resp.StatusCode, sanitizeTeamsError(raw))
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return serverTime, fmt.Errorf("decode JSON: %w", err)
	}
	return serverTime, nil
}

// parseTeamsExpiry извлекает unix-время истечения из префикса "<ts>:..." в username,
// с поправкой на сдвиг часов роутера относительно заголовка HTTP Date.
func parseTeamsExpiry(username string, serverTime time.Time) time.Time {
	now := time.Now()
	if colon := strings.IndexByte(username, ':'); colon > 0 {
		if expUnix, err := strconv.ParseInt(username[:colon], 10, 64); err == nil && expUnix > 1_700_000_000 {
			ref := now
			if !serverTime.IsZero() {
				ref = serverTime
			}
			ttl := time.Unix(expUnix, 0).Sub(ref) - teamsExpiryMargin
			if ttl > time.Minute {
				return now.Add(ttl)
			}
		}
	}
	return now.Add(teamsFallbackTTL)
}

func sanitizeTeamsError(raw []byte) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		var parts []string
		for _, k := range []string{"error_code", "error_msg", "code", "statusCode", "statusText", "reason"} {
			if v, ok := m[k]; ok {
				parts = append(parts, fmt.Sprintf("%s=%v", k, v))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func newUUIDv4() string {
	return accounts.NewUUIDv4()
}

func randomGuestName() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "User-" + hex.EncodeToString(b[:])
}
