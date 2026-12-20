package routing

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"
	"unicode"
)

type importRequest struct {
	Revision uint64 `json:"revision"`
	Source   string `json:"source,omitempty"`
	Name     string `json:"name,omitempty"`
	Input    string `json:"input,omitempty"`
}
type change struct {
	Server
	Action    string `json:"action"`
	Transport string `json:"transport,omitempty"`
	Security  string `json:"security,omitempty"`
	Flow      string `json:"flow,omitempty"`
}
type previewImport struct {
	Token   string   `json:"token"`
	Source  Object   `json:"source"`
	Changes []change `json:"changes"`
}
type staged struct {
	kind    string
	token   string
	until   time.Time
	draft   Draft
	private catalog
}
type identity struct {
	address                              string
	port                                 uint16
	transport, security, sni, host, path string
}

func (p profile) identity() identity {
	return identity{p.Address, p.Port, p.Transport, p.Security, p.SNI, p.Host, p.Path}
}

var ambiguous = errors.New("несколько серверов совпадают. Уточните адреса или добавьте серверы отдельно")

func display(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 128 || strings.ContainsAny(s, "/?#@%=\\") || strings.Contains(s, "://") || uuidPattern.MatchString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fallback
	}
	return s
}

// Match on connection endpoint, never on a display name, order or password.
func merge(d *Draft, c catalog, source Object, items []candidate) ([]change, error) {
	old := map[identity]Server{}
	other := make([]Server, 0, len(d.Servers))
	for _, s := range d.Servers {
		if s.Source != source.ID {
			other = append(other, s)
			continue
		}
		p, ok := c.Profiles[s.ID]
		if !ok {
			return nil, ambiguous
		}
		k := p.identity()
		if _, exists := old[k]; exists {
			return nil, ambiguous
		}
		old[k] = s
	}
	seen := map[identity]bool{}
	changes := make([]change, 0, len(items))
	for _, item := range items {
		p := item.Profile
		k := p.identity()
		if seen[k] {
			return nil, ambiguous
		}
		seen[k] = true
		s, ok := old[k]
		action := "added"
		if !ok {
			label := item.Label
			for _, private := range []string{p.User, p.PublicKey, p.ShortID, p.Path} {
				if len(private) >= 8 && strings.Contains(strings.ToLower(label), strings.ToLower(private)) {
					label = ""
					break
				}
			}
			s = Server{Object: Object{ID: rand.Text(), Name: display(label, "Сервер "+rand.Text()[:5])}, Source: source.ID}
		} else {
			action = "unchanged"
			if !reflect.DeepEqual(c.Profiles[s.ID], p) {
				action = "updated"
			}
			delete(old, k)
		}
		c.Profiles[s.ID] = p
		other = append(other, s)
		changes = append(changes, change{s, action, p.Transport, p.Security, p.Flow})
	}
	for _, s := range d.Servers {
		if s.Source == source.ID {
			if _, remove := old[c.Profiles[s.ID].identity()]; remove {
				changes = append(changes, change{Server: s, Action: "removed"})
				delete(c.Profiles, s.ID)
			}
		}
	}
	d.Servers = other
	if _, e := Compile(*d); e != nil {
		return nil, e
	}
	if data, e := json.Marshal(*d); e != nil || len(data) > maxDraft {
		return nil, tooLarge
	}
	return changes, nil
}

func (m *Module) prepare(w http.ResponseWriter, r *http.Request) {
	m.prepareWith(w, r, fetch)
}
func (m *Module) prepareWith(w http.ResponseWriter, r *http.Request, download func(context.Context, string) ([]byte, error)) {
	var req importRequest
	if decode(http.MaxBytesReader(w, r.Body, 2*maxImport), &req) != nil {
		problem(w, 400, "Проверьте данные для импорта.")
		return
	}
	m.mu.Lock()
	saved, _, e := m.readLocked()
	var c catalog
	if e == nil {
		c, e = m.openLocked(saved)
	}
	generation := m.generation
	m.mu.Unlock()
	if e != nil {
		problem(w, 500, broken.Error())
		return
	}
	if req.Revision != saved.Revision {
		problem(w, 409, "Загрузите текущий черновик.")
		return
	}
	source := Object{ID: rand.Text(), Name: display(req.Name, "Мои серверы")}
	input := strings.TrimSpace(req.Input)
	if req.Source != "" {
		source = Object{}
		for _, v := range saved.Sources {
			if v.ID == req.Source {
				source = v
				break
			}
		}
		if _, managed := c.Links[req.Source]; !managed || source.ID == "" {
			problem(w, 422, "Выберите ранее импортированный источник.")
			return
		}
		if input == "" {
			input = c.Links[source.ID]
			if input == "" {
				problem(w, 422, "Для этого источника повторно укажите ссылку или профиль.")
				return
			}
		}
	} else {
		saved.Sources = append(saved.Sources, source)
	}
	if strings.HasPrefix(input, "https://") {
		for id, existing := range c.Links {
			if id != source.ID && existing == input {
				problem(w, 422, "Эта подписка уже добавлена. Обновите существующий источник.")
				return
			}
		}
	}
	data := []byte(input)
	link := ""
	if strings.HasPrefix(input, "https://") {
		link = input
		data, e = download(r.Context(), link)
		if e != nil {
			problem(w, 502, fetchFailed.Error())
			return
		}
	}
	items, e := parseProfiles(data)
	if e != nil {
		problem(w, 422, e.Error())
		return
	}
	c.Links[source.ID] = link
	changes, e := merge(&saved.Draft, c, source, items)
	if e != nil {
		problem(w, 422, e.Error())
		return
	}
	token := m.stage("import", generation, saved.Draft, c)
	if token == "" {
		problem(w, 409, "Черновик изменился. Повторите предпросмотр.")
		return
	}
	send(w, 200, previewImport{token, source, changes})
}

func (m *Module) stage(kind string, generation uint64, d Draft, c catalog) string {
	token := rand.Text()
	m.mu.Lock()
	if generation != m.generation {
		m.mu.Unlock()
		return ""
	}
	m.pending = &staged{kind, token, time.Now().Add(5 * time.Minute), d, c}
	if m.expiry != nil {
		m.expiry.Stop()
	}
	m.expiry = time.AfterFunc(5*time.Minute, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.pending != nil && m.pending.token == token {
			m.pending = nil
		}
	})
	m.mu.Unlock()
	return token
}

func (m *Module) confirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if decode(http.MaxBytesReader(w, r.Body, 1024), &req) != nil {
		problem(w, 400, "Проверьте подтверждение.")
		return
	}
	m.mu.Lock()
	p := m.pending
	if p == nil || r.URL.Path != "/"+p.kind+"/confirm" || p.token != req.Token || !time.Now().Before(p.until) {
		m.mu.Unlock()
		problem(w, 409, "Повторите предпросмотр импорта.")
		return
	}
	current, _, e := m.readLocked()
	if e != nil {
		m.mu.Unlock()
		problem(w, 500, broken.Error())
		return
	}
	if p.draft.Revision != current.Revision {
		m.mu.Unlock()
		problem(w, 409, "Черновик изменился.")
		return
	}
	next := p.draft
	next.Revision++
	e = m.saveLocked(next, p.private)
	m.mu.Unlock()
	if e != nil {
		problem(w, 500, "Не удалось сохранить импорт. Прежняя версия сохранена.")
		return
	}
	send(w, 200, next)
}
