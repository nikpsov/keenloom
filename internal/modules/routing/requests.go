package routing

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Запросы не попадают в журнал процесса. Поток живёт только пока открыто окно панели.
func (h *apiHandlers) Requests(w http.ResponseWriter, r *http.Request) {
	if !h.mgr.isRunning() {
		writeError(w, http.StatusConflict, "Маршрутизация выключена", "NOT_RUNNING")
		return
	}
	flush, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unavailable", 500)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.mgr.clash.baseURL+"/logs?level=info", nil)
	if err != nil {
		http.Error(w, "invalid endpoint", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, "retry: 3000\n\n")
	flush.Flush()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	scanner := bufio.NewScanner(resp.Body)
	// Ограничиваем частоту передачи событий на загруженном роутере.
	var start time.Time
	var count int
	for scanner.Scan() {
		if time.Since(start) >= time.Second {
			start = time.Now()
			count = 0
		}
		if count >= 40 {
			continue
		}
		var row struct{ Payload string }
		if json.Unmarshal(scanner.Bytes(), &row) != nil {
			continue
		}
		if !strings.Contains(row.Payload, "exchanged ") && !strings.Contains(row.Payload, "outbound connection to ") && !strings.Contains(row.Payload, "outbound packet connection to ") {
			continue
		}
		if len(row.Payload) > 1024 {
			continue
		}
		data, _ := json.Marshal(row.Payload)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flush.Flush()
		count++
	}
}
