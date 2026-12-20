package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
)

const maxDraft = 512 << 10

func (m *Module) PurgeData(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.invalidateLocked()
	for _, path := range []string{m.path + ".active", m.path + ".pool", m.path, m.path + ".key"} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func decode(r io.Reader, dst any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("лишние данные")
	}
	return nil
}

func (m *Module) readLocked() (savedDraft, *Plan, error) {
	f, err := os.Open(m.path)
	if errors.Is(err, os.ErrNotExist) {
		d := Draft{Default: Exit{Via: "direct"}}
		plan, err := Compile(d)
		return savedDraft{Draft: d}, plan, err
	}
	if err != nil {
		return savedDraft{}, nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile {
		return savedDraft{}, nil, errors.New("не удалось прочитать черновик")
	}
	var d savedDraft
	if err = decode(bytes.NewReader(data), &d); err != nil {
		return savedDraft{}, nil, err
	}
	plan, err := Compile(d.Draft)
	return d, plan, err
}

func send(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, code int, s string) { send(w, code, map[string]string{"error": s}) }
func (m *Module) draft(w http.ResponseWriter, r *http.Request) {
	var next Draft
	if r.Method == http.MethodPut {
		if decode(http.MaxBytesReader(w, r.Body, maxDraft), &next) != nil {
			problem(w, 400, "Проверьте формат и размер черновика.")
			return
		}
		if _, err := Compile(next); err != nil {
			problem(w, 422, err.Error())
			return
		}
	}
	m.mu.Lock()
	current, _, err := m.readLocked()
	if err != nil {
		m.mu.Unlock()
		problem(w, 500, "Не удалось открыть сохранённый черновик.")
		return
	}
	if r.Method == http.MethodGet {
		m.mu.Unlock()
		send(w, 200, current.Draft)
		return
	}
	if next.Revision != current.Revision {
		m.mu.Unlock()
		problem(w, 409, "Черновик уже изменён. Загрузите последнюю версию.")
		return
	}
	next.Revision++
	err = m.editLocked(current, next)
	if errors.Is(err, invalidOwner) || errors.Is(err, tooLarge) {
		m.mu.Unlock()
		problem(w, 422, err.Error())
		return
	}
	m.mu.Unlock()
	if err != nil {
		problem(w, 500, "Не удалось сохранить черновик.")
		return
	}
	send(w, 200, next)
}

func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Draft *Draft `json:"draft,omitempty"`
		Query Query  `json:"query"`
	}
	if decode(http.MaxBytesReader(w, r.Body, maxDraft+65536), &req) != nil {
		problem(w, 400, "Проверьте формат запроса.")
		return
	}
	var p *Plan
	var err error
	if req.Draft == nil {
		m.mu.Lock()
		_, p, err = m.readLocked()
		m.mu.Unlock()
		if err != nil {
			problem(w, 500, "Не удалось открыть сохранённый черновик.")
			return
		}
	} else {
		p, err = Compile(*req.Draft)
	}
	if err != nil {
		problem(w, 422, err.Error())
		return
	}
	result, err := p.Forecast(req.Query)
	if err != nil {
		problem(w, 422, err.Error())
		return
	}
	send(w, 200, result)
}
