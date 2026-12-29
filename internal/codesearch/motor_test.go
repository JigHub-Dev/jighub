package codesearch_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
)

const goMain = "package main\n\nimport \"fmt\"\n\n// Servidor atiende peticiones.\nfunc main() {\n\tfmt.Println(\"hola\")\n\tfmt.Println(\"HOLA\")\n}\n\nfunc ServidorHTTP() {}\n"

func repo() fakejigd.Repo {
	v1 := map[string]string{
		"main.go":              goMain,
		"README.md":            "# Proyecto\n\nUsa `ServidorHTTP` para servir.\n",
		"internal/web/a.go":    "package web\n\nfunc handleA() { TODO() }\n",
		"internal/web/b.go":    "package web\n\nfunc handleB() {}\n",
		"internal/db/db.go":    "package db\n\nvar id = 1\nvar valid = 2\n",
		"data/blob.bin":        "\x00\x01\x02binario",
		"web/app.min.js":       strings.Repeat("var a=1;", 4000),
		"docs/ñandú.txt":       "el ñandú corre\n",
		"internal/web/notas.t": "nada\n",
	}
	v2 := map[string]string{}
	for k, v := range v1 {
		v2[k] = v
	}
	v2["internal/web/a.go"] = "package web\n\nfunc handleA() { TODO(); otra() }\n"
	v2["nuevo.go"] = "package main\n\nfunc nuevo() {}\n"
	return fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: v1},
		{Agent: "luis", Motive: "cambia a", Task: "t2", Files: v2},
	}}
}

type fixture struct{ fj *fakejigd.Server }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return &fixture{fj: fakejigd.New(t, repo())}
}

func (f *fixture) snapshot(t *testing.T, tx uint64) *codesearch.Snapshot {
	t.Helper()
	s, err := codesearch.Walk(context.Background(), f.fj.Client, "jig", tx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) search(t *testing.T, s *codesearch.Snapshot, o codesearch.Options, filt codesearch.Filters) codesearch.Result {
	t.Helper()
	m, err := codesearch.Compile(o)
	if err != nil {
		t.Fatal(err)
	}
	var files []codesearch.File
	for _, x := range s.Files {
		if filt.PathFilter()(x.Path) {
			files = append(files, x)
		}
	}
	res, err := codesearch.Search(context.Background(), codesearch.Request{Files: files, Matcher: m, Context: 2,
		Engine: codesearch.EngineFor(f.fj.Client, "jig", s.Tx, "", len(s.Files))})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func paths(r codesearch.Result) string {
	var p []string
	for _, f := range r.Files {
		p = append(p, f.Path)
	}
	return strings.Join(p, ",")
}

func TestWalkListsEveryFileWithHashAndLastTx(t *testing.T) {
	f := newFixture(t)
	s := f.snapshot(t, 2)
	if len(s.Files) != 10 {
		t.Fatalf("archivos = %d, se esperaban 10", len(s.Files))
	}
	byPath := map[string]codesearch.File{}
	for _, x := range s.Files {
		byPath[x.Path] = x
	}
	if a := byPath["internal/web/a.go"]; a.LastTx != 2 || a.Hash == "" {
		t.Errorf("a.go: %+v", a)
	}
	if b := byPath["internal/web/b.go"]; b.LastTx != 1 {
		t.Errorf("b.go no cambió en @2: %+v", b)
	}
	for i := 1; i < len(s.Files); i++ {
		if s.Files[i-1].Path >= s.Files[i].Path {
			t.Fatal("la instantánea debe salir ordenada por ruta")
		}
	}
}

// Con la instantánea anterior solo se listan las carpetas tocadas, y el resultado es el mismo que recorriendo todo.
func TestWalkReusesUntouchedFolders(t *testing.T) {
	v1 := map[string]string{"a/x/uno.go": "1", "a/y/dos.go": "2", "b/tres.go": "3", "c/d/cuatro.go": "4", "raiz.txt": "r"}
	v2 := map[string]string{"a/x/uno.go": "1 cambiado", "a/y/dos.go": "2", "b/tres.go": "3", "c/d/cuatro.go": "4", "raiz.txt": "r"}
	v3 := map[string]string{"a/x/uno.go": "1 cambiado", "b/tres.go": "3", "c/d/cuatro.go": "4", "raiz.txt": "r", "e/cinco.go": "5"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Files: v1}, {Files: v2}, {Files: v3}}})
	ctx := context.Background()
	var prev *codesearch.Snapshot
	calls := []int{}
	for tx := uint64(1); tx <= 3; tx++ {
		before := fj.Calls("tree")
		s, err := codesearch.Walk(ctx, fj.Client, "jig", tx, prev)
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, fj.Calls("tree")-before)
		full, err := codesearch.Walk(ctx, fj.Client, "jig", tx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(s, full) {
			t.Fatalf("@%d: %+v, recorriendo todo %+v", tx, s.Files, full.Files)
		}
		prev = s
	}
	// @1: raíz, a, a/x, a/y, b, c, c/d. @2: raíz, a, a/x. @3 (se borra a/y/dos.go y nace e): raíz, a, e.
	if calls[0] != 7 || calls[1] != 3 || calls[2] != 3 {
		t.Errorf("llamadas a tree: %v", calls)
	}
}

func TestSearchLiteralCaseWordAndRegex(t *testing.T) {
	f := newFixture(t)
	s := f.snapshot(t, 2)
	none := codesearch.Filters{}

	// literal sin distinguir mayúsculas: «hola» y «HOLA» en main.go
	r := f.search(t, s, codesearch.Options{Pattern: "hola"}, none)
	if paths(r) != "main.go" || r.Files[0].Found.Matches != 2 {
		t.Fatalf("literal: %s %+v", paths(r), r.Files)
	}
	// distinguiendo mayúsculas solo la minúscula
	r = f.search(t, s, codesearch.Options{Pattern: "hola", CaseSensitive: true}, none)
	if paths(r) != "main.go" || r.Files[0].Found.Matches != 1 || r.Files[0].Found.Blocks[0][0].N == 0 {
		t.Fatalf("mayúsculas: %s", paths(r))
	}
	// palabra completa: «id» no está en «valid»
	r = f.search(t, s, codesearch.Options{Pattern: "id", CaseSensitive: true, Word: true}, none)
	if paths(r) != "internal/db/db.go" || r.Files[0].Found.Matches != 1 {
		t.Fatalf("palabra: %s %+v", paths(r), r.Files[0].Found)
	}
	r = f.search(t, s, codesearch.Options{Pattern: "id", CaseSensitive: true}, codesearch.Filters{Paths: []string{"db.go"}})
	if len(r.Files) != 1 || r.Files[0].Found.Matches != 2 {
		t.Fatalf("sin palabra completa también «valid»: %+v", r.Files)
	}
	// regex con grupos y alternancia
	r = f.search(t, s, codesearch.Options{Pattern: `func (handle[AB])\(`, Regex: true, CaseSensitive: true}, none)
	if paths(r) != "internal/web/a.go,internal/web/b.go" {
		t.Fatalf("regex: %s", paths(r))
	}
	r = f.search(t, s, codesearch.Options{Pattern: `^func (main|nuevo)\(`, Regex: true, CaseSensitive: true}, none)
	if paths(r) != "main.go,nuevo.go" {
		t.Fatalf("regex con anclas: %s", paths(r))
	}
	// una expresión sin literales preseleccionables igual busca en todos los archivos de texto
	r = f.search(t, s, codesearch.Options{Pattern: `\d+`, Regex: true}, none)
	if paths(r) != "internal/db/db.go" {
		t.Fatalf("sin literales: %s", paths(r))
	}
	// Unicode
	r = f.search(t, s, codesearch.Options{Pattern: "ñandú", CaseSensitive: true}, none)
	if paths(r) != "docs/ñandú.txt" {
		t.Fatalf("unicode: %s", paths(r))
	}
	// nada
	r = f.search(t, s, codesearch.Options{Pattern: "no-existe-esto"}, none)
	if len(r.Files) != 0 || r.Lines != 0 {
		t.Fatalf("vacío: %+v", r)
	}
	// los omitidos (binario, minificado) no aparecen aunque contengan el texto
	r = f.search(t, s, codesearch.Options{Pattern: "var a=1"}, none)
	if len(r.Files) != 0 {
		t.Fatalf("minificado: %s", paths(r))
	}
}

func TestSearchFiltersAndOldTx(t *testing.T) {
	f := newFixture(t)
	s2 := f.snapshot(t, 2)
	r := f.search(t, s2, codesearch.Options{Pattern: "func", CaseSensitive: true}, codesearch.Filters{Paths: []string{"internal/web"}})
	if paths(r) != "internal/web/a.go,internal/web/b.go" {
		t.Fatalf("ruta: %s", paths(r))
	}
	r = f.search(t, s2, codesearch.Options{Pattern: "func", CaseSensitive: true}, codesearch.Filters{Paths: []string{"*.go"}, NotPaths: []string{"internal"}})
	if paths(r) != "main.go,nuevo.go" {
		t.Fatalf("-ruta: %s", paths(r))
	}
	r = f.search(t, s2, codesearch.Options{Pattern: "Servidor"}, codesearch.Filters{Langs: []string{"markdown"}})
	if paths(r) != "README.md" {
		t.Fatalf("lenguaje: %s", paths(r))
	}
	// en @1 la búsqueda ve el contenido de entonces
	s1 := f.snapshot(t, 1)
	r = f.search(t, s1, codesearch.Options{Pattern: "otra()"}, codesearch.Filters{})
	if len(r.Files) != 0 {
		t.Fatalf("@1 no tiene «otra()»: %s", paths(r))
	}
	r = f.search(t, s2, codesearch.Options{Pattern: "otra()"}, codesearch.Filters{})
	if paths(r) != "internal/web/a.go" {
		t.Fatalf("@2 sí: %s", paths(r))
	}
	r = f.search(t, s1, codesearch.Options{Pattern: "nuevo"}, codesearch.Filters{})
	if len(r.Files) != 0 {
		t.Fatalf("nuevo.go no existe en @1: %s", paths(r))
	}
}

func TestSearchCutsAtMaxMatches(t *testing.T) {
	files := map[string]string{}
	for i := 0; i < 30; i++ {
		files[fmt.Sprintf("d/f%02d.txt", i)] = strings.Repeat("aguja en el pajar\n", 100) // 100 coincidencias cada una
	}
	f := &fixture{fj: fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Files: files}}})}
	res := f.search(t, f.snapshot(t, 1), codesearch.Options{Pattern: "aguja"}, codesearch.Filters{})
	if !res.Cut || res.Lines != 1000 || len(res.Files) != 10 {
		t.Fatalf("Cut=%v Lines=%d Files=%d", res.Cut, res.Lines, len(res.Files))
	}
}
