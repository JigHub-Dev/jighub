package md

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Ataques: cada documento se pinta en menos de un segundo y dice que sale como texto.
func TestRenderAttacks(t *testing.T) {
	cols := 30_000
	attacks := map[string]string{
		"corchetes":        strings.Repeat("[", 400_000),
		"énfasis":          strings.Repeat("a_ *a ", 50_000),
		"citas anidadas":   strings.Repeat(">", 200_000),
		"listas anidadas":  strings.Repeat("- ", 100_000) + "x",
		"desplegables":     strings.Repeat(":::details x\n", 20_000),
		"bomba de tabla":   strings.Repeat("a|", cols) + "\n" + strings.Repeat("-|", cols) + "\n" + strings.Repeat("x\n", 60_000),
		"tabla en cita":    "> " + strings.Repeat("a|", 2000) + "\n> " + strings.Repeat("-|", 2000) + "\n" + strings.Repeat("> x\n", 5000),
		"demasiado grande": strings.Repeat("hola\n", 200_000),
		"notas al pie":     strings.Repeat("x[^1]\n", 5000),
		"nota con citas":   "[^a]: " + strings.Repeat(">", 520_000),
		"nota con listas":  "[^a]: " + strings.Repeat("- ", 260_000) + "x",
		"cabecera ancha":   strings.Repeat("|", 520_000) + "\n|-|",
		"cabecera sin |":   strings.Repeat("|", 520_000) + "\n:-",
		"cabecera en cita": "> " + strings.Repeat("|", 520_000) + "\n--",
	}
	render := map[string]func([]byte) (string, error){
		"Render":       func(b []byte) (string, error) { return Render(context.Background(), b) },
		"RenderReadme": func(b []byte) (string, error) { return RenderReadme(b, HTMLOptions{}) },
		"RenderRich":   func(b []byte) (string, error) { return RenderRich(b, nil) },
		"RenderWith":   func(b []byte) (string, error) { return RenderWith(b, Options{}) },
	}
	for name, src := range attacks {
		for how, f := range render {
			start := time.Now()
			out, err := f([]byte(src))
			if err != nil || !strings.Contains(out, "<pre") {
				t.Fatalf("%s/%s: debía salir como texto: %v", name, how, err)
			}
			if d := time.Since(start); d > time.Second {
				t.Fatalf("%s/%s: tardó %s", name, how, d)
			}
		}
		start := time.Now()
		Tokens(context.Background(), []byte(src))
		Tasks(context.Background(), []byte(src))
		SuggestionBlocks(context.Background(), []byte(src))
		Neutralize(context.Background(), src)
		Qualify(context.Background(), src, "p")
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%s: analizar tardó %s", name, d)
		}
	}
}

// Una definición de nota al pie es un contenedor más: no esconde los que la siguen en la línea.
func TestContainersCountFootnoteDefinitions(t *testing.T) {
	deep := strings.Repeat(">", maxContainers+1)
	for _, line := range []string{
		"[^a]: " + deep,
		"[^a]:" + deep,
		"  [^a]:\t" + deep,
		"> - 1. [^a]: " + deep,
		`[^a\]b]: ` + deep,
		strings.Repeat("[^a]: ", maxContainers+1),
	} {
		if n := containers([]byte(line)); n <= maxContainers {
			t.Errorf("%.20q: %d contenedores", line, n)
		}
	}
	for line, want := range map[string]int{
		"[^1]: una nota":     1,
		"[^a] texto > x":     0,
		"[^ ]: > x":          0,
		"[^a[b]: > x":        0,
		"[enlace]: /destino": 0,
	} {
		if n := containers([]byte(line)); n != want {
			t.Errorf("%q: %d contenedores, no %d", line, n, want)
		}
	}
}

// Miles de `#N` distintos en un texto no son miles de consultas: cuentan los primeros y las menciones siguen todas.
func TestTokensCapsDistinctReferences(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30_000; i++ {
		b.WriteString("#1 #" + itoa(uint64(i)) + " ")
		if i%1000 == 0 {
			b.WriteString("\n\n")
		}
	}
	b.WriteString("@ana")
	refs, mentions := 0, 0
	for _, tok := range tokensOf([]byte(b.String())) {
		switch tok.Kind {
		case TokItem:
			refs++
		case TokMention:
			mentions++
		}
	}
	if refs != maxTextRefs || mentions != 1 {
		t.Fatalf("referencias %d y menciones %d", refs, mentions)
	}
}

func TestNormalDocumentsAreNotCostly(t *testing.T) {
	doc := "# Título\n\n> [!NOTE]\n> hola\n\n- a\n  - b\n\n| a | b |\n|---|:-:|\n" + strings.Repeat("| 1 | 2 |\n", 500) + "\n- - -\n\n```go\nfunc f() {}\n```\n"
	if tooCostly([]byte(doc)) {
		t.Fatal("un documento normal no pasa de los topes")
	}
}
