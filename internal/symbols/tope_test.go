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

// Ataque: 1 MiB con medio millón de apariciones de la palabra. Se copiaba la línea en cada una (unos 125 MB por archivo, y
// se leían seis a la vez); lo que se guarda y lo que se pide de paso no puede crecer con ellas.
func TestOccurrencesAttackManyUses(t *testing.T) {
	line := strings.Repeat("ab ", 99) + "\n"
	src := []byte(strings.Repeat(line, MaxBytes/len(line)))
	for _, lang := range []string{Python, Go, JavaScript} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		u := OccurrencesIn(lang, src, "ab")
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 24<<20 {
			t.Errorf("%s: pidió %d MiB", lang, used>>20)
		}
		if u.Count != 99*(MaxBytes/len(line)) || len(u.Lines) != keptUses || u.Lines[0].Text == "" || u.Lines[1].Line != 1 || u.Lines[1].Col != 4 {
			t.Errorf("%s: %d usos, %d líneas", lang, u.Count, len(u.Lines))
		}
	}
}

// Miles de líneas en blanco tras una declaración no se recorren una vez por línea.
func TestExtentAttackBlankLines(t *testing.T) {
	src := []byte("const a =\n" + strings.Repeat("\n", 900_000) + "1;\n")
	start := time.Now()
	for range 6 {
		Extent(TypeScript, src, 1)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("tardó %s", d)
	}
}
