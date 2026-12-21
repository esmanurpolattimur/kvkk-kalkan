package policy

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"gopkg.in/yaml.v3"

	"github.com/esmanurpolattimur/kvkk-kalkan/internal/detect"
)

// Categories lists the policy categories in display order.
var Categories = []detect.Category{detect.Kisisel, detect.OzelNitelikli, detect.Sir, detect.Enjeksiyon}

// Clone returns a deep copy that can be changed without affecting p.
func (p *Policy) Clone() *Policy {
	c := *p
	c.Kategoriler = maps.Clone(p.Kategoriler)
	if c.Kategoriler == nil {
		c.Kategoriler = map[detect.Category]Action{}
	}
	c.Hedefler = maps.Clone(p.Hedefler)
	c.AracGeriCozme.Izinli = slices.Clone(p.AracGeriCozme.Izinli)
	c.Rapor.Alicilar = slices.Clone(p.Rapor.Alicilar)
	c.Uyari.Alicilar = slices.Clone(p.Uyari.Alicilar)
	c.Uyari.Olaylar = slices.Clone(p.Uyari.Olaylar)
	c.AgGecitleri = slices.Clone(p.AgGecitleri)
	c.OzelKurallar = slices.Clone(p.OzelKurallar)
	c.SSO.Yoneticiler = slices.Clone(p.SSO.Yoneticiler)
	c.SSO.Izleyiciler = slices.Clone(p.SSO.Izleyiciler)
	for i := range c.OzelKurallar {
		c.OzelKurallar[i].Sozluk = slices.Clone(p.OzelKurallar[i].Sozluk)
	}
	return &c
}

// Live holds the policy in force. Readers get an immutable snapshot;
// updates are serialised, validated and published atomically, so a
// request is always decided by one whole policy.
type Live struct {
	mu  sync.Mutex
	cur atomic.Pointer[Policy]
}

// NewLive starts with p.
func NewLive(p *Policy) *Live {
	l := &Live{}
	l.cur.Store(p)
	return l
}

// Get returns the current policy. Callers must not modify it.
func (l *Live) Get() *Policy { return l.cur.Load() }

// Update applies change to a copy of the current policy, validates it,
// runs persist (if not nil) and only then publishes the copy. If any
// step fails, the policy in force does not change.
func (l *Live) Update(change func(*Policy) error, persist func(old, new *Policy) error) (old, updated *Policy, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	old = l.cur.Load()
	next := old.Clone()
	if err := change(next); err != nil {
		return old, nil, err
	}
	if err := next.Validate(); err != nil {
		return old, nil, err
	}
	if persist != nil {
		if err := persist(old, next); err != nil {
			return old, nil, err
		}
	}
	l.cur.Store(next)
	return old, next, nil
}

// SaveSettings writes the category actions and yerelde_maskele of p into
// the YAML file at path, keeping every other key and the comments. The
// file is created if it does not exist and replaced atomically.
func SaveSettings(path string, p *Policy) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(data)) > 0 {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("%s okunamadı: %w", path, err)
		}
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: en üst düzey bir eşlem (anahtar: değer) değil", path)
	}
	kats := mappingAt(root, "kategoriler")
	for _, c := range Categories {
		if a, ok := p.Kategoriler[c]; ok {
			setScalar(kats, string(c), string(a), "!!str")
		}
	}
	setScalar(root, "yerelde_maskele", strconv.FormatBool(p.YereldeMaskele), "!!bool")

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	enc.Close()
	return writeAtomic(path, buf.Bytes())
}

func mappingAt(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			if v.Kind != yaml.MappingNode {
				comment := v.LineComment
				*v = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", LineComment: comment}
			}
			return v
		}
	}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
	return v
}

func setScalar(m *yaml.Node, key, value, tag string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			v := m.Content[i+1]
			if v.Kind == yaml.ScalarNode {
				v.Value, v.Tag, v.Style = value, tag, 0
				return
			}
			m.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value, LineComment: v.LineComment}
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value})
}

func writeAtomic(path string, data []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	os.Chmod(tmp, mode)
	return os.Rename(tmp, path)
}
