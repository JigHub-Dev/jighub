package codesearch

import (
	"fmt"
	"strings"
	"testing"
)

// Nombres largos o sin fin de extensiones distintas no llenan la memoria de lenguajes.
func TestLanguageMemoryIsCapped(t *testing.T) {
	long := strings.Repeat("z", 8<<10)
	Language("dir/a." + long)
	if _, ok := langCache.Load("." + long); ok {
		t.Fatal("se recordó una extensión de 8 KiB")
	}
	for i := range maxLangCache + 50 {
		Language(fmt.Sprintf("dir/a.ext%d", i))
	}
	n := 0
	langCache.Range(func(k, _ any) bool {
		n++
		return true
	})
	if n > maxLangCache {
		t.Fatalf("claves: %d, tope %d", n, maxLangCache)
	}
	Language("dir/a.nueva")
	if _, ok := langCache.Load(".nueva"); !ok {
		t.Error("llena, ya no recuerda lo nuevo")
	}
}
