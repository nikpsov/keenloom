package routing

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/nikpsov/keenloom/internal/sysmon"
)

const maxEntries = 8192
const maxListBytes = 256 << 10

type listFile struct {
	URL string `json:"url,omitempty"`
	SRS []byte `json:"srs,omitempty"`
}
type listRequest struct {
	Revision   uint64 `json:"revision"`
	ID         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Text       string `json:"text,omitempty"`
	File       []byte `json:"file,omitempty"`
	URL        string `json:"url,omitempty"`
	Subdomains *bool  `json:"subdomains,omitempty"`
}
type listPreview struct {
	Token      string   `json:"token"`
	List       SiteList `json:"list"`
	Rules      []string `json:"rules"`
	Duplicates int      `json:"duplicates"`
	Estimated  int      `json:"estimatedBytes"`
	Binary     bool     `json:"binary"`
}

func listBudget(lists []SiteList) (int, error) {
	total := 0
	for _, l := range lists {
		if len(l.Entries) > maxEntries {
			return 0, tooLarge
		}
		total += 256
		for _, s := range l.Entries {
			total += len(s) + 128
			if total > 2<<20 {
				return 0, tooLarge
			}
		}
	}
	return total, nil
}

func normalizeList(data []byte) ([]string, int, error) {
	if len(data) > maxListBytes {
		return nil, 0, tooLarge
	}
	seen := map[string]bool{}
	var entries []string
	size, duplicates := 0, 0
	add := func(s string) error {
		s = strings.ToLower(strings.TrimSpace(s))
		p, err := netip.ParsePrefix(s)
		switch {
		case err == nil && routingIP(p.Addr()):
			s = p.Masked().String()
			if p.Bits() == p.Addr().BitLen() {
				s = p.Addr().String()
			}
		case domain(strings.TrimPrefix(s, "*.")):
		default:
			a, e := netip.ParseAddr(s)
			if e != nil || !routingIP(a) {
				return errors.New("укажите домен, IP или подсеть")
			}
			s = a.String()
		}
		if seen[s] {
			duplicates++
			return nil
		}
		size += len(s) + 1
		if size > maxListBytes || len(entries) >= maxEntries {
			return tooLarge
		}
		seen[s] = true
		entries = append(entries, s)
		return nil
	}
	if bytes.HasPrefix(data, []byte("SRS")) && len(data) > 3 && data[3] < 32 {
		if e := decodeSRS(data, add); e != nil {
			return nil, 0, e
		}
	} else {
		if !utf8.Valid(data) {
			return nil, 0, errors.New("нужен текст UTF-8 или двоичный SRS")
		}
		i := 0
		for line := range strings.SplitSeq(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
			i++
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if e := add(line); e != nil {
				return nil, 0, fmt.Errorf("строка %d: %w", i, e)
			}
		}
	}
	if len(entries) == 0 {
		return nil, 0, errors.New("список не содержит адресов")
	}
	return entries, duplicates, nil
}

func (m *Module) prepareList(w http.ResponseWriter, r *http.Request) {
	m.listWith(w, r, fetch)
}
func (m *Module) listWith(w http.ResponseWriter, r *http.Request, download func(context.Context, string) ([]byte, error)) {
	var req listRequest
	if decode(http.MaxBytesReader(w, r.Body, maxDraft), &req) != nil {
		problem(w, 400, "Проверьте формат и размер списка.")
		return
	}
	count := 0
	for _, present := range []bool{req.Text != "", req.File != nil, req.URL != ""} {
		if present {
			count++
		}
	}
	if req.URL != "" && (!strings.HasPrefix(req.URL, "https://") || len(req.URL) > 8192) {
		problem(w, 422, "Укажите HTTPS-ссылку на список.")
		return
	}
	if count > 1 || count == 0 && req.ID == "" {
		problem(w, 422, "Выберите один источник списка.")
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
	l := SiteList{Object: Object{ID: rand.Text(), Name: strings.TrimSpace(req.Name)}}
	idx := len(saved.Lists)
	if req.ID != "" {
		for i, old := range saved.Lists {
			if old.ID == req.ID {
				idx = i
				l = old
				if req.Name != "" {
					l.Name = strings.TrimSpace(req.Name)
				}
				break
			}
		}
		if idx == len(saved.Lists) {
			problem(w, 404, "Список не найден.")
			return
		}
		if count == 0 {
			req.URL = c.Files[l.ID].URL
			if req.URL == "" {
				problem(w, 422, "Повторно укажите текст или файл.")
				return
			}
		}
	}
	if req.Subdomains != nil {
		l.Subdomains = *req.Subdomains
	}
	for _, a := range saved.Lists {
		if a.ID != l.ID && (strings.EqualFold(a.Name, l.Name) || req.URL != "" && c.Files[a.ID].URL == req.URL) {
			send(w, 409, map[string]string{"error": "Используйте существующий список.", "id": a.ID})
			return
		}
	}
	data := req.File
	if req.Text != "" {
		data = []byte(req.Text)
	}
	if req.URL != "" {
		data, e = download(r.Context(), req.URL)
		if e != nil {
			problem(w, 502, "Не удалось загрузить список по HTTPS.")
			return
		}
	}
	if len(data) > maxListBytes {
		problem(w, 413, "Размер списка превышает 256 КиБ.")
		return
	}
	// Reserve headroom for the previous plan, candidate, SRS expansion and serialization.
	avail := sysmon.AvailableMemoryKB() * 1024
	if avail != 0 && avail < 2*(uint64(len(data))*8+2<<20) {
		problem(w, 507, "Недостаточно свободной памяти для импорта.")
		return
	}
	var duplicates int
	l.Entries, duplicates, e = normalizeList(data)
	if e != nil {
		problem(w, 422, e.Error())
		return
	}
	file := listFile{URL: req.URL}
	if bytes.HasPrefix(data, []byte("SRS")) && len(data) > 3 && data[3] < 32 {
		if l.Subdomains {
			problem(w, 422, "SRS уже задаёт правила для поддоменов.")
			return
		}
		file.SRS = data
	}
	if c.Files == nil {
		c.Files = map[string]listFile{}
	}
	if file.URL != "" || file.SRS != nil {
		c.Files[l.ID] = file
	} else {
		delete(c.Files, l.ID)
	}
	if idx == len(saved.Lists) {
		saved.Lists = append(saved.Lists, l)
	} else {
		saved.Lists[idx] = l
	}
	estimate, e := listBudget(saved.Lists)
	if e != nil || avail != 0 && uint64(estimate)*4 > avail {
		problem(w, 507, "Уменьшите число адресов в списках.")
		return
	}
	if b, err := json.Marshal(saved.Draft); err != nil || len(b) > maxDraft {
		problem(w, 413, "Черновик превысит 512 КиБ. Уменьшите список.")
		return
	}
	if b, err := json.Marshal(c); err != nil || len(b) > 2<<20 {
		problem(w, 413, "Не хватает места в каталоге для исходного файла.")
		return
	}
	if _, e = Compile(saved.Draft); e != nil {
		problem(w, 422, e.Error())
		return
	}
	affected := []string{}
	for _, rule := range saved.Rules {
		for _, id := range rule.Lists {
			if id == l.ID {
				affected = append(affected, rule.ID)
				break
			}
		}
	}
	token := m.stage("lists", generation, saved.Draft, c)
	if token == "" {
		problem(w, 409, "Черновик изменился. Повторите предпросмотр.")
		return
	}
	send(w, 200, listPreview{token, l, affected, duplicates, estimate, file.SRS != nil})
}
