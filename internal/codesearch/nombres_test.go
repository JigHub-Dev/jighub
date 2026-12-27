package codesearch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestBuscarArchivosPorNombre(t *testing.T) {
	var files []File
	for _, p := range []string{
		"cmd/server/main.go", "docs/server.md", "internal/web/server.go", "internal/web/server_test.go",
		"internal/web/server_templ.go", "server/README.md",
	} {
		files = append(files, File{Path: p})
	}
	find := func(raw string, limit int) ([]string, int) {
		t.Helper()
		q, err := ParseNames(raw)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		hits, total, err := Named(context.Background(), files, q, limit)
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		var out []string
		for _, h := range hits {
			out = append(out, h.Path)
		}
		return out, total
	}
	// El nombre exacto (con o sin extensión) primero, la carpeta al final y lo generado detrás de todo.
	got, total := find("server", 10)
	want := []string{"docs/server.md", "internal/web/server.go", "internal/web/server_test.go", "server/README.md", "cmd/server/main.go", "internal/web/server_templ.go"}
	if !slices.Equal(got, want) || total != 6 {
		t.Errorf("server: %d %v", total, got)
	}
	if got, total := find("server", 2); !slices.Equal(got, want[:2]) || total != 6 {
		t.Errorf("con tope: %d %v", total, got)
	}
	if got, _ := find("*_test.go", 10); !slices.Equal(got, []string{"internal/web/server_test.go"}) {
		t.Errorf("patrón: %v", got)
	}
	if got, _ := find("web server lenguaje:go -ruta:_templ -ruta:_test", 10); !slices.Equal(got, []string{"internal/web/server.go"}) {
		t.Errorf("palabras y filtros: %v", got)
	}
	// Solo filtros: un listado por orden de ruta, que se sigue con After.
	q, err := ParseNames("ruta:internal/**")
	if err != nil {
		t.Fatal(err)
	}
	q.After = "internal/web/server.go"
	hits, total, err := Named(context.Background(), files, q, 10)
	if err != nil || total != 3 || len(hits) != 2 || hits[0].Path != "internal/web/server_templ.go" || hits[1].Path != "internal/web/server_test.go" {
		t.Errorf("listado: %d %v %v", total, hits, err)
	}
	for _, raw := range []string{"", "x agente:ana", "a b c d e f g h i j k"} {
		var bad *QueryError
		if _, err := ParseNames(raw); !errors.As(err, &bad) {
			t.Errorf("%q: %v", raw, err)
		}
	}
	var unknown *UnknownLangError
	if _, err := ParseNames("x lenguaje:klingon"); !errors.As(err, &unknown) {
		t.Errorf("lenguaje: %v", err)
	}
}

// Acortar la lista antes de mirar ruta por ruta no cambia lo que sale, ni por nombre ni con filtros.
func TestNarrowNoCambiaLoQueSale(t *testing.T) {
	var files []File
	for i := range narrowFrom + 500 {
		files = append(files, File{Path: fmt.Sprintf("d%02d/Sub/archivo_%05d.go", i%40, i)})
	}
	files = append(files, File{Path: "zz/Makefile"}, File{Path: "zz/vendor/makefile.go"})
	snap := (&Snapshot{Files: files}).tidy()
	ctx := context.Background()
	clean, _, err := snap.Select(ctx, Filters{})
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range [][]string{{"MAKEFILE"}, {"archivo_00042"}, {"sub", "0001"}, {"zz", "make"}, {"nada"}, {"go"}} {
		q := NameQuery{Words: words, InName: true}
		want, total, err := Named(ctx, clean, q, 6)
		if err != nil {
			t.Fatal(err)
		}
		got, n, err := Named(ctx, snap.Narrow(clean, words[0]), q, 6)
		if err != nil || n != total || !slices.Equal(got, want) {
			t.Errorf("%v: %d %v, se esperaba %d %v (%v)", words, n, got, total, want, err)
		}
	}
	for _, raw := range []string{"ruta:D07/", "ruta:vendor", "archivo:makefile", "archivo:Sub/archivo_00042.go", "ruta:d07 -ruta:_00007", "ruta:*.go ruta:zz", "ruta:nada"} {
		_, filt := ParseQuery(raw)
		want, noise, err := Select(ctx, filt, files)
		if err != nil {
			t.Fatal(err)
		}
		got, n, err := snap.Select(ctx, filt)
		if err != nil || n != noise || !slices.Equal(got, want) {
			t.Errorf("%s: %d archivos, se esperaban %d (%v)", raw, len(got), len(want), err)
		}
	}
}
