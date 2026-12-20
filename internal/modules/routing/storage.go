package routing

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"

	"github.com/nikpsov/keenloom/internal/config"
)

// Only Draft may cross the API boundary.
type savedDraft struct {
	Draft
	Sealed []byte `json:"sealed,omitempty"`
}
type catalog struct {
	Files    map[string]listFile `json:"files,omitempty"`
	Links    map[string]string
	Profiles map[string]profile
}

const maxFile = 4 << 20

var tooLarge = errors.New("превышен размер каталога")
var broken = errors.New("не удалось открыть данные подключений")

func (m *Module) cipherLocked(create bool) (cipher.AEAD, error) {
	path := m.path + ".key"
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && create {
		key = make([]byte, 32)
		_, _ = rand.Read(key)
		err = config.WriteFileAtomic(path, key, 0600)
	}
	if err != nil || len(key) != 32 {
		return nil, broken
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, broken
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func aad(rev uint64) []byte { return []byte("keenloom-routing-v1:" + strconv.FormatUint(rev, 10)) }
func (m *Module) openLocked(s savedDraft) (catalog, error) {
	c := catalog{Links: map[string]string{}, Profiles: map[string]profile{}}
	if len(s.Sealed) == 0 {
		return c, nil
	}
	if err := m.unsealLocked(s, &c); err != nil || c.Links == nil || c.Profiles == nil {
		return catalog{}, broken
	}
	return c, nil
}
func (m *Module) unsealLocked(s savedDraft, target any) error {
	a, err := m.cipherLocked(false)
	if err != nil {
		return broken
	}
	plain, err := a.Open(nil, nil, s.Sealed, aad(s.Revision))
	if err != nil || json.Unmarshal(plain, target) != nil {
		return broken
	}
	return nil
}
func (m *Module) saveLocked(d Draft, c catalog) error {
	if b, e := json.Marshal(d); e != nil || len(b) > maxDraft {
		return tooLarge
	}
	saved := savedDraft{Draft: d}
	if len(c.Profiles)+len(c.Links)+len(c.Files) > 0 {
		data, e := json.Marshal(c)
		if e != nil || len(data) > 2<<20 {
			return tooLarge
		}
		a, e := m.cipherLocked(true)
		if e != nil {
			return e
		}
		saved.Sealed = a.Seal(nil, nil, data, aad(d.Revision))
	}
	data, e := json.Marshal(saved)
	if e != nil || len(data) > maxFile {
		return tooLarge
	}
	if e = config.WriteFileAtomic(m.path, data, 0600); e == nil {
		m.invalidateLocked()
	}
	return e
}

// Removing objects drops their credentials in the same commit. A draft edit
// cannot silently transfer a subscribed server to a different source.
func (m *Module) editLocked(current savedDraft, next Draft) error {
	c, e := m.openLocked(current)
	if e != nil {
		return e
	}
	sources := map[string]bool{}
	for _, s := range next.Sources {
		sources[s.ID] = true
	}
	for id := range c.Links {
		if !sources[id] {
			delete(c.Links, id)
		}
	}
	owners := map[string]string{}
	for _, s := range current.Servers {
		owners[s.ID] = s.Source
	}
	keep := map[string]bool{}
	for _, s := range next.Servers {
		if _, ok := c.Profiles[s.ID]; ok && owners[s.ID] != s.Source {
			return invalidOwner
		}
		if _, managed := c.Links[s.Source]; managed && owners[s.ID] != s.Source {
			return invalidOwner
		}
		keep[s.ID] = true
	}
	for id := range c.Profiles {
		if !keep[id] {
			delete(c.Profiles, id)
		}
	}
	// A manual content edit detaches an old remote or binary source.
	old := make(map[string]SiteList)
	for _, l := range current.Lists {
		old[l.ID] = l
	}
	files := make(map[string]listFile)
	for _, l := range next.Lists {
		if f, ok := c.Files[l.ID]; ok && l.Subdomains == old[l.ID].Subdomains && slices.Equal(l.Entries, old[l.ID].Entries) {
			files[l.ID] = f
		}
	}
	c.Files = files
	return m.saveLocked(next, c)
}

var invalidOwner = errors.New("нельзя менять источник импортированного сервера")
