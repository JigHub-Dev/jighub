package symbols

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// Ataque: miles de clases anidadas; cada símbolo llevaba la cadena de todos sus ámbitos (gigabytes).
func TestExtractAttackNestedScopes(t *testing.T) {
	src := []byte(strings.Repeat("class Abcdefghij {\n", 40_000))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	syms := Extract(JavaScript, src)
	runtime.ReadMemStats(&after)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("tardó %s", d)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 200<<20 {
		t.Fatalf("pidió %d MiB", used>>20)
	}
	for _, s := range syms {
		if len(s.Scope) > maxScopeNames*(maxScopeName+1) {
			t.Fatalf("ámbito de %d bytes", len(s.Scope))
		}
	}
}

// Un NUL en la línea de una declaración hacía que PostgreSQL rechazara la versión entera y el índice no pasara de ese archivo.
func TestExtractSigWithoutNUL(t *testing.T) {
	syms := Extract(Python, []byte("SEP = '\x00'\n"))
	if len(syms) != 1 || strings.ContainsRune(syms[0].Sig, 0) {
		t.Fatalf("símbolos: %+v", syms)
	}
}
