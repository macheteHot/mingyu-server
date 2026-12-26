package textutil

import (
	"sync"

	"github.com/go-ego/gocc"
)

var (
	t2sOnce sync.Once
	t2s     *gocc.Converter
	s2tOnce sync.Once
	s2t     *gocc.Converter
)

// Simplify converts Traditional Chinese to Simplified Chinese. It returns the
// input unchanged when the converter cannot be loaded, so aliases are always
// safe to generate during indexing.
func Simplify(s string) string {
	if s == "" {
		return s
	}
	t2sOnce.Do(func() {
		t2s, _ = gocc.New("t2s")
	})
	if t2s == nil {
		return s
	}
	return t2s.Convert(s)
}

// Traditional converts Simplified Chinese to Traditional Chinese. It is only
// used for lookups against catalogs that store the traditional form; storage
// keeps the original text. It returns the input unchanged when the converter
// cannot be loaded.
func Traditional(s string) string {
	if s == "" {
		return s
	}
	s2tOnce.Do(func() {
		s2t, _ = gocc.New("s2t")
	})
	if s2t == nil {
		return s
	}
	return s2t.Convert(s)
}
