package searchwatch

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/codesearch"
)

func TestSoloLoNuevoCuenta(t *testing.T) {
	file := func(path string, lines ...string) codesearch.FileResult {
		var b codesearch.Block
		for i, l := range lines {
			b = append(b, codesearch.Line{N: i + 1, Text: l, Hit: true})
		}
		return codesearch.FileResult{File: codesearch.File{Path: path}, Found: &codesearch.Found{Blocks: []codesearch.Block{b}}}
	}
	seen, n := merge(nil, []codesearch.FileResult{file("a.go", "x := 1")})
	if n != 1 {
		t.Fatalf("primera: %d", n)
	}
	if _, n = merge(seen, []codesearch.FileResult{file("a.go", "  x := 1")}); n != 0 {
		t.Errorf("sangrar o mover no es nuevo: %d", n)
	}
	seen2, n := merge(seen, []codesearch.FileResult{file("a.go", "x := 1", "x := 1"), file("b.go", "x := 1")})
	if n != 2 {
		t.Errorf("otra igual y otro archivo: %d", n)
	}
	gone, _ := merge(seen2, nil)
	if _, n = merge(gone, []codesearch.FileResult{file("b.go", "x := 1")}); n != 0 {
		t.Errorf("lo que faltó un pase no vuelve como nuevo: %d", n)
	}
}

func TestElAvisoNoLlevaClaves(t *testing.T) {
	key := "ghp_" + strings.Repeat("a1B2c3D4e5F6", 3)
	title, href := Notice(Search{Query: key}, "acme", "web", 7, 1)
	if strings.Contains(title, key) || strings.Contains(href, key) {
		t.Errorf("la clave sale: %q %q", title, href)
	}
}

// «tronco:» sale de la consulta: hace falta un proyecto, no admite «agente:» y el aviso enlaza a ese tronco.
func TestBusquedaDeOtroTronco(t *testing.T) {
	ctx := context.Background()
	p, err := parse(ctx, Search{Query: "proyecto:acme/web tronco:v1 viejaFuncion"})
	if err != nil || p.trunk != "v1" || p.rng.Project != "acme/web" {
		t.Fatalf("%+v %v", p, err)
	}
	if p, err = parse(ctx, Search{Query: `proyecto:acme/web "tronco:v1"`}); err != nil || p.trunk != "" {
		t.Errorf("entre comillas es texto: %q %v", p.trunk, err)
	}
	for _, q := range []string{"tronco:v1 x", "org:acme tronco:v1 x", "proyecto:acme/web tronco:v1 agente:ana x", "proyecto:acme/web tronco:@3 x"} {
		if _, err := parse(ctx, Search{Query: q}); err == nil {
			t.Errorf("%q no se puede guardar", q)
		}
	}
	_, href := Notice(Search{Query: "proyecto:acme/web tronco:v1 x"}, "acme", "web", 7, 1)
	for _, want := range []string{"/acme/web/buscar?", "tronco=v1", "en=v1%407", "q=x"} {
		if !strings.Contains(href, want) {
			t.Errorf("enlace %q sin %q", href, want)
		}
	}
}
