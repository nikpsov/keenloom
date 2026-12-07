package turnbroker

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	defaultVKLoginBase = "https://login.vk.ru"
	defaultVKAPIBase   = "https://api.vk.ru"
	defaultVKQRClient  = "6287487"
	vkQRUserAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type VKQRStartResult struct {
	SessionID string `json:"sessionId"`
	AuthURL   string `json:"authUrl"`
	AuthCode  string `json:"authCode,omitempty"`
	QRDataURL string `json:"qrDataUrl"`
	ExpiresAt int64  `json:"expiresAt"`
}

type VKQRPollResult struct {
	Status   string `json:"status"` // pending | scanned | need_otp | confirmed | declined | expired | error
	Message  string `json:"message,omitempty"`
	Token    string `json:"-"`
	Cookies  string `json:"-"`
	UserID   int64  `json:"userId,omitempty"`
	Label    string `json:"-"`
	TargetID string `json:"-"`
}

type VKQRValidateResult struct {
	Status  string `json:"status"` // ok | incorrect | expired | error
	Message string `json:"message,omitempty"`
}

type vkQRSession struct {
	id         string
	uuid       string
	label      string
	targetID   string
	anonToken  string
	authHash   string
	authURL    string
	expiresAt  time.Time
	httpClient *http.Client
}

type VKQRManager struct {
	loginBase string
	apiBase   string
	clientID  string
	transport http.RoundTripper

	mu       sync.Mutex
	sessions map[string]*vkQRSession
}

func NewVKQRManager(transport http.RoundTripper) *VKQRManager {
	return &VKQRManager{
		loginBase: defaultVKLoginBase,
		apiBase:   defaultVKAPIBase,
		clientID:  defaultVKQRClient,
		transport: transport,
		sessions:  make(map[string]*vkQRSession),
	}
}

func (m *VKQRManager) newSessionClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Timeout:   20 * time.Second,
		Jar:       jar,
		Transport: m.transport,
	}
}

func (m *VKQRManager) pruneLocked(now time.Time) {
	for id, s := range m.sessions {
		if now.After(s.expiresAt.Add(2 * time.Minute)) {
			delete(m.sessions, id)
		}
	}
}

// Start инициирует новую QR-сессию VK ID (get_anonym_token -> auth.getAuthCode)
// и возвращает data:image/png;base64 QR-код для сканирования приложением VK.
func (m *VKQRManager) Start(ctx context.Context, label, targetID, deviceName string) (VKQRStartResult, error) {
	if strings.TrimSpace(deviceName) == "" {
		deviceName = "keenloom"
	}
	client := m.newSessionClient()

	// Шаг 1: получаем анонимный токен VK Web (client_id=6287487).
	anonToken, err := m.fetchAnonToken(ctx, client)
	if err != nil {
		return VKQRStartResult{}, fmt.Errorf("получение анонимного токена VK: %w", err)
	}

	// Шаг 2: запрашиваем QR-код auth.getAuthCode.
	form := url.Values{
		"client_id":        {m.clientID},
		"device_name":      {deviceName},
		"force_regenerate": {"1"},
		"auth_code_flow":   {"0"},
		"anonymous_token":  {anonToken},
	}
	endpoint := fmt.Sprintf("%s/method/auth.getAuthCode?v=5.207&client_id=%s", m.apiBase, url.QueryEscape(m.clientID))
	raw, err := vkQRPostForm(ctx, client, endpoint, form)
	if err != nil {
		return VKQRStartResult{}, fmt.Errorf("auth.getAuthCode: %w", err)
	}

	var codeResp struct {
		Response struct {
			AuthCode  string `json:"auth_code"`
			AuthHash  string `json:"auth_hash"`
			AuthURL   string `json:"auth_url"`
			ExpiresIn int64  `json:"expires_in"`
		} `json:"response"`
		Error *struct {
			ErrorCode int    `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &codeResp); err != nil {
		return VKQRStartResult{}, fmt.Errorf("разбор ответа auth.getAuthCode: %w", err)
	}
	if codeResp.Error != nil {
		return VKQRStartResult{}, fmt.Errorf("VK API %d: %s", codeResp.Error.ErrorCode, codeResp.Error.ErrorMsg)
	}
	if codeResp.Response.AuthHash == "" || codeResp.Response.AuthURL == "" {
		return VKQRStartResult{}, errors.New("VK не вернул auth_hash / auth_url для QR-кода")
	}

	png, err := qrcode.Encode(codeResp.Response.AuthURL, qrcode.Medium, 256)
	if err != nil {
		return VKQRStartResult{}, fmt.Errorf("генерация QR PNG: %w", err)
	}

	expUnix := codeResp.Response.ExpiresIn
	var expTime time.Time
	if expUnix > 1_000_000_000 {
		expTime = time.Unix(expUnix, 0)
	} else if expUnix > 0 {
		expTime = time.Now().Add(time.Duration(expUnix) * time.Second)
	} else {
		expTime = time.Now().Add(3 * time.Minute)
	}

	sid := randHex(12)
	sess := &vkQRSession{
		id:         sid,
		uuid:       randHex(8),
		label:      strings.TrimSpace(label),
		targetID:   strings.TrimSpace(targetID),
		anonToken:  anonToken,
		authHash:   codeResp.Response.AuthHash,
		authURL:    codeResp.Response.AuthURL,
		expiresAt:  expTime,
		httpClient: client,
	}

	m.mu.Lock()
	m.pruneLocked(time.Now())
	m.sessions[sid] = sess
	m.mu.Unlock()

	return VKQRStartResult{
		SessionID: sid,
		AuthURL:   sess.authURL,
		AuthCode:  codeResp.Response.AuthCode,
		QRDataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		ExpiresAt: expTime.Unix(),
	}, nil
}

// Poll проверяет статус QR-входа через auth.checkAuthCode и при подтверждении (status=2)
// обменивает super_app_token на рабочий web access_token VK (vk1.a.*).
func (m *VKQRManager) Poll(ctx context.Context, sid string) (VKQRPollResult, error) {
	m.mu.Lock()
	sess, ok := m.sessions[sid]
	m.mu.Unlock()
	if !ok {
		return VKQRPollResult{Status: "expired", Message: "QR-сессия не найдена или истекла"}, nil
	}
	if time.Now().After(sess.expiresAt) {
		m.deleteSession(sid)
		return VKQRPollResult{Status: "expired", Message: "Срок действия QR-кода истёк — сгенерируйте новый"}, nil
	}

	form := url.Values{
		"client_id":       {m.clientID},
		"web_auth":        {"1"},
		"auth_hash":       {sess.authHash},
		"anonymous_token": {sess.anonToken},
	}
	endpoint := fmt.Sprintf("%s/method/auth.checkAuthCode?v=5.207&client_id=%s", m.apiBase, url.QueryEscape(m.clientID))
	raw, err := vkQRPostForm(ctx, sess.httpClient, endpoint, form)
	if err != nil {
		return VKQRPollResult{}, fmt.Errorf("auth.checkAuthCode: %w", err)
	}

	var checkResp struct {
		Response struct {
			Status        int    `json:"status"`
			AccessToken   string `json:"access_token"`
			SuperAppToken string `json:"super_app_token"`
			UserID        int64  `json:"user_id"`
			NeedPassword  bool   `json:"need_password"`
		} `json:"response"`
		Error *struct {
			ErrorCode int    `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &checkResp); err != nil {
		return VKQRPollResult{}, fmt.Errorf("разбор ответа auth.checkAuthCode: %w", err)
	}
	if checkResp.Error != nil {
		msg := checkResp.Error.ErrorMsg
		if strings.Contains(strings.ToLower(msg), "captcha") {
			m.deleteSession(sid)
			return VKQRPollResult{Status: "error", Message: "VK запросил капчу — используйте расширение Chrome или ручной импорт токена"}, nil
		}
		return VKQRPollResult{}, fmt.Errorf("VK API %d: %s", checkResp.Error.ErrorCode, msg)
	}

	if checkResp.Response.NeedPassword {
		m.deleteSession(sid)
		return VKQRPollResult{
			Status:  "error",
			Message: "На аккаунте VK включён дополнительный пароль при QR-входе — используйте расширение Chrome или импорт remixsid",
		}, nil
	}

	switch checkResp.Response.Status {
	case 0:
		return VKQRPollResult{Status: "pending", Message: "Отсканируйте QR-код камерой или в приложении VK"}, nil
	case 1:
		return VKQRPollResult{Status: "scanned", Message: "QR-код отсканирован — подтвердите вход в приложении VK"}, nil
	case 5:
		return VKQRPollResult{Status: "need_otp", Message: "Введите 6-значный код, который появился в приложении VK"}, nil
	case 3:
		m.deleteSession(sid)
		return VKQRPollResult{Status: "declined", Message: "Вход отклонён в приложении VK"}, nil
	case 4:
		m.deleteSession(sid)
		return VKQRPollResult{Status: "expired", Message: "Срок действия QR-кода истёк — сгенерируйте новый"}, nil
	case 2:
		// Подтверждено! Получаем рабочий access_token для VK Calls API.
		tok := strings.TrimSpace(checkResp.Response.AccessToken)
		uid := checkResp.Response.UserID
		if tok == "" && strings.TrimSpace(checkResp.Response.SuperAppToken) != "" {
			exTok, exUID, exErr := m.exchangeSuperAppToken(ctx, sess, checkResp.Response.SuperAppToken)
			if exErr != nil {
				m.deleteSession(sid)
				return VKQRPollResult{Status: "error", Message: "Вход подтверждён, но обмен токена VK не удался: " + exErr.Error()}, nil
			}
			tok = exTok
			if uid == 0 {
				uid = exUID
			}
		}
		if tok == "" {
			m.deleteSession(sid)
			return VKQRPollResult{Status: "error", Message: "VK подтвердил вход, но не вернул access_token"}, nil
		}
		cookies := extractJarCookies(sess.httpClient.Jar, m.loginBase)
		m.deleteSession(sid)
		return VKQRPollResult{
			Status:   "confirmed",
			Message:  "Вход в VK подтверждён",
			Token:    tok,
			Cookies:  cookies,
			UserID:   uid,
			Label:    sess.label,
			TargetID: sess.targetID,
		}, nil
	default:
		return VKQRPollResult{Status: "pending", Message: fmt.Sprintf("Ожидание подтверждения (статус %d)", checkResp.Response.Status)}, nil
	}
}

// ValidateCode отправляет 6-значный код подтверждения из мобильного приложения VK
// в auth.validateAuthCode, когда auth.checkAuthCode вернул status=5 (NEED_OTP).
func (m *VKQRManager) ValidateCode(ctx context.Context, sid, code string) (VKQRValidateResult, error) {
	cleanCode := strings.Join(strings.Fields(code), "")
	if cleanCode == "" {
		return VKQRValidateResult{Status: "incorrect", Message: "Введите код из приложения VK"}, nil
	}

	m.mu.Lock()
	sess, ok := m.sessions[sid]
	m.mu.Unlock()
	if !ok {
		return VKQRValidateResult{Status: "expired", Message: "QR-сессия не найдена или истекла — сгенерируйте новый QR-код"}, nil
	}
	if time.Now().After(sess.expiresAt) {
		m.deleteSession(sid)
		return VKQRValidateResult{Status: "expired", Message: "Время ввода кода истекло — сгенерируйте новый QR-код"}, nil
	}

	form := url.Values{
		"client_id":       {m.clientID},
		"auth_hash":       {sess.authHash},
		"validation_code": {cleanCode},
		"anonymous_token": {sess.anonToken},
		"access_token":    {sess.anonToken},
	}
	endpoint := fmt.Sprintf("%s/method/auth.validateAuthCode?v=5.207&client_id=%s", m.apiBase, url.QueryEscape(m.clientID))
	raw, err := vkQRPostForm(ctx, sess.httpClient, endpoint, form)
	if err != nil {
		return VKQRValidateResult{}, fmt.Errorf("auth.validateAuthCode: %w", err)
	}

	var valResp struct {
		Response struct {
			Status int `json:"status"`
		} `json:"response"`
		Error *struct {
			ErrorCode int    `json:"error_code"`
			ErrorMsg  string `json:"error_msg"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &valResp); err != nil {
		return VKQRValidateResult{}, fmt.Errorf("разбор ответа auth.validateAuthCode: %w", err)
	}
	if valResp.Error != nil {
		return VKQRValidateResult{}, fmt.Errorf("VK API %d: %s", valResp.Error.ErrorCode, valResp.Error.ErrorMsg)
	}

	switch valResp.Response.Status {
	case 0: // OK
		return VKQRValidateResult{Status: "ok", Message: "Код принят — завершаем авторизацию VK…"}, nil
	case 1: // INCORRECT_CODE
		return VKQRValidateResult{Status: "incorrect", Message: "Неверный код — проверьте цифры в приложении VK и введите снова"}, nil
	case 2: // SESSION_ERROR
		m.deleteSession(sid)
		return VKQRValidateResult{Status: "expired", Message: "Время ввода кода истекло — сгенерируйте новый QR-код"}, nil
	default:
		return VKQRValidateResult{Status: "error", Message: fmt.Sprintf("Не удалось подтвердить код (статус %d)", valResp.Response.Status)}, nil
	}
}

func (m *VKQRManager) deleteSession(sid string) {
	m.mu.Lock()
	delete(m.sessions, sid)
	m.mu.Unlock()
}

func (m *VKQRManager) fetchAnonToken(ctx context.Context, client *http.Client) (string, error) {
	form := url.Values{
		"client_id": {m.clientID},
		"version":   {"1"},
		"app_id":    {m.clientID},
	}
	raw, err := vkQRPostForm(ctx, client, m.loginBase+"/?act=get_anonym_token", form)
	if err != nil {
		return "", err
	}
	var resp struct {
		Type string `json:"type"`
		Data struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", err
	}
	if resp.Data.AccessToken == "" {
		return "", errors.New("пустой anonymous_token от login.vk.ru")
	}
	return resp.Data.AccessToken, nil
}

func (m *VKQRManager) exchangeSuperAppToken(ctx context.Context, sess *vkQRSession, superTok string) (string, int64, error) {
	// Шаг A: connect_code_auth устанавливает веб-куки (remixsid) и может сразу вернуть access_token.
	form1 := url.Values{
		"token":         {superTok},
		"version":       {"1"},
		"app_id":        {m.clientID},
		"uuid":          {sess.uuid},
		"service_group": {""},
		"expire_time":   {"0"},
	}
	raw1, err := vkQRPostForm(ctx, sess.httpClient, m.loginBase+"/?act=connect_code_auth", form1)
	if err == nil {
		var r1 struct {
			Type string `json:"type"`
			Data struct {
				AccessToken string `json:"access_token"`
				UserID      int64  `json:"user_id"`
			} `json:"data"`
		}
		if json.Unmarshal(raw1, &r1) == nil && r1.Data.AccessToken != "" {
			return r1.Data.AccessToken, r1.Data.UserID, nil
		}
	}

	// Шаг B: web_token использует полученные куки (remixsid) из Jar для выдачи vk1.a.* токена.
	form2 := url.Values{
		"version": {"1"},
		"app_id":  {m.clientID},
	}
	raw2, err := vkQRPostForm(ctx, sess.httpClient, m.loginBase+"/?act=web_token", form2)
	if err != nil {
		return "", 0, err
	}
	var r2 struct {
		Type string `json:"type"`
		Data struct {
			AccessToken string `json:"access_token"`
			UserID      int64  `json:"user_id"`
		} `json:"data"`
		ErrorInfo string `json:"error_info"`
	}
	if err := json.Unmarshal(raw2, &r2); err != nil {
		return "", 0, err
	}
	if r2.Data.AccessToken == "" {
		return "", 0, fmt.Errorf("web_token не вернул access_token (%s)", r2.ErrorInfo)
	}
	return r2.Data.AccessToken, r2.Data.UserID, nil
}

func extractJarCookies(jar http.CookieJar, baseURL string) string {
	if jar == nil {
		return ""
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	cookies := jar.Cookies(u)
	if len(cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if c.Name != "" && c.Value != "" {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

func vkQRPostForm(ctx context.Context, client *http.Client, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", vkQRUserAgent)
	req.Header.Set("Origin", "https://id.vk.ru")
	req.Header.Set("Referer", "https://id.vk.ru/")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
