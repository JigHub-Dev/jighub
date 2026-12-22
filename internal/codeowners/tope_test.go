package codeowners

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Ataque: cientos de miles de reglas por cada ruta de un cambio.
func TestParseAttackRules(t *testing.T) {
	start := time.Now()
	f := Parse(strings.Repeat("a*b*c @x\n", 100_000) + strings.Repeat("z", 100_000) + " @y\n")
	paths := make([]string, 200)
	for i := range paths {
		paths[i] = strings.Repeat("abc/", 20) + "f"
	}
	f.Suggest(paths)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("tardó %s", d)
	}
	if len(f.Rules) > maxRules || len(f.Warnings) > maxWarnings {
		t.Fatalf("%d reglas y %d avisos", len(f.Rules), len(f.Warnings))
	}
}

// Ataque: una línea con decenas de miles de responsables, por cientos de rutas.
func TestParseAttackOwners(t *testing.T) {
	var b strings.Builder
	b.WriteString("*")
	for i := range 40_000 {
		b.WriteString(" @p" + strconv.Itoa(i))
	}
	start := time.Now()
	f := Parse(b.String())
	paths := make([]string, 5000)
	for i := range paths {
		paths[i] = "a/" + strconv.Itoa(i)
	}
	groups, _, partial := f.Suggest(paths)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("tardó %s", d)
	}
	if !f.Cut || !partial || len(f.Rules) != 1 || len(f.Rules[0].Owners) != maxOwners || len(groups) != 0 || f.CutLine != 1 {
		t.Fatalf("sin tope: %v %v %d línea %d", f.Cut, partial, len(groups), f.CutLine)
	}
}

// Ataque: quinientas reglas largas son megas de expresiones compiladas.
func TestParseAttackPatternMemory(t *testing.T) {
	for name, line := range map[string]string{
		"literales":     strings.Repeat("z", maxPattern) + " @x\n",
		"de la raíz":    "/" + strings.Repeat("z", maxPattern-1) + " @x\n",
		"interrogación": "/" + strings.Repeat("z", maxPattern-maxStars-1) + strings.Repeat("?", maxStars) + " @x\n",
		"carpetas":      strings.Repeat("**/a/", maxStars/2) + strings.Repeat("z", maxPattern-60) + " @x\n",
	} {
		src := strings.Repeat(line, maxRules)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		f := Parse(src)
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > 24<<20 {
			t.Errorf("%s: leerlo asignó %d MB", name, got>>20)
		}
		if !f.Cut || len(f.Rules) == 0 {
			t.Errorf("%s: debía quedarse en una parte: %d reglas", name, len(f.Rules))
		}
	}
}

// Cortado no da dueños a medias: la regla que falta podía ganar. La línea se dice aunque los avisos ya estuvieran llenos.
func TestCutFileNamesNoOwners(t *testing.T) {
	junk := strings.Repeat("x correo@ejemplo.com\n", maxWarnings+1)
	for name, c := range map[string]struct {
		src  string
		line int
	}{
		"demasiadas reglas": {junk + strings.Repeat("a @viejo\n", maxRules) + "seg/ @seguridad\n", maxRules + 1},
		"patrones largos":   {strings.Repeat(strings.Repeat("z", maxPattern)+" @viejo\n", 120) + "seg/ @seguridad\n", maxPatternBytes/maxPattern + 1},
		"un patrón enorme":  {"* @viejo\n" + strings.Repeat("z", maxPattern+1) + " @x\nseg/ @seguridad\n", 2},
	} {
		f := Parse(c.src)
		groups, unowned, partial := f.Suggest([]string{"seg/clave", "a"})
		if !f.Cut || f.CutLine != c.line || f.CutWhy == "" {
			t.Errorf("%s: cortado %v en la línea %d (%q), esperaba la %d", name, f.Cut, f.CutLine, f.CutWhy, c.line)
		}
		if len(groups) != 0 || len(unowned) != 0 || !partial {
			t.Errorf("%s: de una parte no salen dueños: %v %v %v", name, groups, unowned, partial)
		}
	}
}
