package netctrl

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
	"github.com/nikpsov/keenloom/internal/exitreg"
	"github.com/nikpsov/keenloom/internal/updateproxy"
)

const (
	directProbeTimeout = 5 * time.Second
	directFailCacheTTL = 2 * time.Minute
)

// UpdateRouteStatus описывает последний фактический маршрут обновлений.
type UpdateRouteStatus struct {
	Mode      string `json:"mode"`                // "direct", "auto", "always"
	LastRoute string `json:"lastRoute,omitempty"` // "direct", "tunnel", "proxy"
	Detail    string `json:"detail,omitempty"`
	DirectOK  *bool  `json:"directOk,omitempty"`
	CheckedAt int64  `json:"checkedAt,omitempty"`
}

// UpdateRouteTracker хранит статус последнего маршрута обновлений и короткий кэш недоступности прямого канала.
type UpdateRouteTracker struct {
	mu              sync.Mutex
	lastRoute       string
	detail          string
	directOK        *bool
	checkedAt       time.Time
	directFailUntil time.Time
}

func (tr *UpdateRouteTracker) Reset() {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.lastRoute = ""
	tr.detail = ""
	tr.directOK = nil
	tr.checkedAt = time.Time{}
	tr.directFailUntil = time.Time{}
	tr.mu.Unlock()
}

func (tr *UpdateRouteTracker) directRecentlyFailed() bool {
	if tr == nil {
		return false
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return time.Now().Before(tr.directFailUntil)
}

func (tr *UpdateRouteTracker) recordDirectFail() {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	v := false
	tr.directOK = &v
	tr.checkedAt = time.Now()
	tr.directFailUntil = time.Now().Add(directFailCacheTTL)
	tr.mu.Unlock()
}

func (tr *UpdateRouteTracker) record(route, detail string, directOK *bool) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.lastRoute = route
	tr.detail = detail
	if directOK != nil {
		v := *directOK
		tr.directOK = &v
		if v {
			tr.directFailUntil = time.Time{}
		}
	}
	tr.checkedAt = time.Now()
	tr.mu.Unlock()
}

// Status возвращает текущее состояние маршрута с учётом активных настроек.
func (tr *UpdateRouteTracker) Status(cfg config.Settings) UpdateRouteStatus {
	mode := "direct"
	switch cfg.EffectiveUpdateMode() {
	case "auto":
		mode = "auto"
	case "always":
		mode = "always"
	}
	st := UpdateRouteStatus{Mode: mode}
	if tr == nil {
		return st
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	st.LastRoute = tr.lastRoute
	st.Detail = tr.detail
	if tr.directOK != nil {
		v := *tr.directOK
		st.DirectOK = &v
	}
	if !tr.checkedAt.IsZero() {
		st.CheckedAt = tr.checkedAt.Unix()
	}
	return st
}

// UpdateTransport routes the HTTP clients used by the package and core updaters.
type UpdateTransport struct {
	Settings *config.SettingsStore
	Exits    *exitreg.Registry
	Proxies  updateproxy.Registry
	Tracker  *UpdateRouteTracker
	// DirectRoundTripper позволяет подменить прямой транспорт в тестах.
	DirectRoundTripper http.RoundTripper
}

func (t UpdateTransport) directFast() http.RoundTripper {
	if t.DirectRoundTripper != nil {
		return t.DirectRoundTripper
	}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   directProbeTimeout,
		ResponseHeaderTimeout: directProbeTimeout,
		DialContext:           (&net.Dialer{Timeout: directProbeTimeout}).DialContext,
	}
}

type updateRouteKey struct{}

// CaptureUpdateRoute сохраняет маршрут последнего перехода конкретного запроса.
// Параллельные проверки ядер обновляют только общий индикатор.
func CaptureUpdateRoute(ctx context.Context) (context.Context, *string) {
	route := new(string)
	return context.WithValue(ctx, updateRouteKey{}, route), route
}

func (t UpdateTransport) recordRoute(req *http.Request, route, detail string, directOK *bool) {
	if dest, ok := req.Context().Value(updateRouteKey{}).(*string); ok {
		*dest = route
	}
	t.Tracker.record(route, detail, directOK)
}

func (t UpdateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cfg := t.Settings.Get()
	mode := cfg.EffectiveUpdateMode()
	if mode == "off" || cfg.UpdateConnection == "" {
		resp, err := t.roundTripDirectDefault(req)
		if err == nil {
			ok := true
			t.recordRoute(req, "direct", "Системное подключение", &ok)
		}
		return resp, err
	}

	// Режим «Авто»: сначала пробуем напрямую (если прямой канал недавно не падал).
	if mode == "auto" && (req.Body == nil || req.GetBody != nil) {
		if !t.Tracker.directRecentlyFailed() {
			resp, err := t.directFast().RoundTrip(req)
			if err == nil {
				ok := true
				t.recordRoute(req, "direct", "Доступно напрямую", &ok)
				return resp, nil
			}
			t.Tracker.recordDirectFail()
			if req.GetBody != nil {
				if body, berr := req.GetBody(); berr == nil {
					req = req.Clone(req.Context())
					req.Body = body
				}
			}
		}
	}

	return t.roundTripConfigured(req, cfg)
}

func (t UpdateTransport) roundTripDirectDefault(req *http.Request) (*http.Response, error) {
	if t.DirectRoundTripper != nil {
		return t.DirectRoundTripper.RoundTrip(req)
	}
	return http.DefaultTransport.RoundTrip(req)
}

func (t UpdateTransport) roundTripConfigured(req *http.Request, cfg config.Settings) (*http.Response, error) {
	kind, name, _ := strings.Cut(cfg.UpdateConnection, ":")
	if kind == "proxy" || kind == "provider" {
		var endpoint *url.URL
		var err error
		if kind == "provider" {
			endpoint, err = t.Proxies.Resolve(name)
		} else {
			endpoint, err = updateproxy.ParseEndpoint(name)
		}
		if err != nil {
			return nil, err
		}
		tr := &http.Transport{
			Proxy:               http.ProxyURL(endpoint),
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 10 * time.Second,
			DialContext:         (&net.Dialer{Timeout: 15 * time.Second}).DialContext,
		}
		resp, err := tr.RoundTrip(req)
		if err == nil {
			detail := "Через прокси"
			if cfg.EffectiveUpdateMode() == "auto" {
				detail = "Прямой доступ недоступен — через прокси"
			}
			t.recordRoute(req, "proxy", detail, nil)
		}
		return resp, err
	}
	if runtime.GOOS != "linux" {
		return nil, fmt.Errorf("выбор интерфейса для обновлений доступен только на Linux")
	}

	if kind == "exit" {
		exit, ok := t.Exits.Get(name)
		if !ok || exit.State != "up" || exit.KernelIface == "" {
			return nil, fmt.Errorf("туннель Keenloom %s недоступен", name)
		}
		name = exit.KernelIface
	}
	iface, err := net.InterfaceByName(name)
	if err != nil || iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return nil, fmt.Errorf("интерфейс %s недоступен для обновлений", name)
	}

	dns := cfg.UpdateDNS
	if dns == "" {
		dns = config.DefaultUpdateDNS
	}
	dialer := &net.Dialer{Timeout: 15 * time.Second, Control: bindUpdateSocket(name)}
	dnsDialer := net.Dialer{Timeout: 5 * time.Second, Control: dialer.Control}
	dialer.Resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dnsDialer.DialContext(ctx, network, net.JoinHostPort(dns, "53"))
		},
	}
	// Each request resolves the selected exit again, including GitHub redirects.
	// A connection from a previous interface or tunnel session cannot be reused.
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, fmt.Errorf("запрос через %s (DNS %s): %w", name, dns, err)
	}
	detail := "Через " + name
	if cfg.EffectiveUpdateMode() == "auto" {
		detail = "Прямой доступ недоступен — через " + name
	}
	t.recordRoute(req, "tunnel", detail, nil)
	return resp, nil
}
