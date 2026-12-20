package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

type ClashClient struct {
	baseURL string
	http    *http.Client
}

func NewClashClient(port int) *ClashClient {
	if port <= 0 {
		port = DefaultClashPort
	}
	return &ClashClient{
		baseURL: fmt.Sprintf("http://127.0.0.1:%d", port),
		http:    &http.Client{Timeout: 6 * time.Second},
	}
}

// SelectProxy мгновенно переключает активный сервер в selector-группе без перезапуска ядра.
func (c *ClashClient) SelectProxy(ctx context.Context, groupTag, memberTag string) error {
	payload, _ := json.Marshal(map[string]string{"name": memberTag})
	endpoint := c.baseURL + "/proxies/" + url.PathEscape(groupTag)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("clash API HTTP %d", resp.StatusCode)
	}
	return nil
}

// ProbeDelay измеряет задержку указанного узла/группы через Clash API.
func (c *ClashClient) ProbeDelay(ctx context.Context, tag string) (int, error) {
	endpoint := fmt.Sprintf("%s/proxies/%s/delay?timeout=5000&url=%s",
		c.baseURL,
		url.PathEscape(tag),
		url.QueryEscape("https://www.gstatic.com/generate_204"),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("узел недоступен (HTTP %d)", resp.StatusCode)
	}
	var res struct {
		Delay int `json:"delay"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return 0, err
	}
	return res.Delay, nil
}

type LiveConnection struct {
	ID       string   `json:"id"`
	Network  string   `json:"network"`
	SourceIP string   `json:"sourceIp"`
	Host     string   `json:"host"`
	DestIP   string   `json:"destIp"`
	DestPort string   `json:"destPort"`
	Rule     string   `json:"rule"`
	Chains   []string `json:"chains"`
	Upload   int64    `json:"upload"`
	Download int64    `json:"download"`
	Start    string   `json:"start"`
}

// ActiveConnections читает текущие активные соединения из RAM sing-box (Clash API) по запросу UI.
// Пока панель закрыта, запросы не выполняются (нулевая фоновая нагрузка).
func (c *ClashClient) ActiveConnections(ctx context.Context) ([]LiveConnection, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/connections", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("clash API HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Connections []struct {
			ID       string `json:"id"`
			Metadata struct {
				Network         string `json:"network"`
				SourceIP        string `json:"sourceIP"`
				Host            string `json:"host"`
				DestinationIP   string `json:"destinationIP"`
				DestinationPort string `json:"destinationPort"`
			} `json:"metadata"`
			Upload   int64    `json:"upload"`
			Download int64    `json:"download"`
			Start    string   `json:"start"`
			Chains   []string `json:"chains"`
			Rule     string   `json:"rule"`
		} `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]LiveConnection, 0, len(payload.Connections))
	for _, item := range payload.Connections {
		out = append(out, LiveConnection{
			ID:       item.ID,
			Network:  item.Metadata.Network,
			SourceIP: item.Metadata.SourceIP,
			Host:     item.Metadata.Host,
			DestIP:   item.Metadata.DestinationIP,
			DestPort: item.Metadata.DestinationPort,
			Rule:     item.Rule,
			Chains:   item.Chains,
			Upload:   item.Upload,
			Download: item.Download,
			Start:    item.Start,
		})
	}
	return out, nil
}
