package codesearch_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/dbtest"
)

// newProject crea una organización y un proyecto mínimos y devuelve el id del proyecto.
func newProject(t *testing.T, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var org uuid.UUID
	slug := "o" + uuid.NewString()[:8]
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ($1, 'Equipo') RETURNING id`, slug).Scan(&org); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'jig', 'jig', 'jig') RETURNING id`, org).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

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

type fixture struct {
	pool *pgxpool.Pool
	pid  uuid.UUID
	fj   *fakejigd.Server
	ix   *codesearch.Indexer
}

func newFixture(t *testing.T, pool *pgxpool.Pool) *fixture {
	t.Helper()
	fj := fakejigd.New(t, repo())
	return &fixture{pool: pool, pid: newProject(t, pool), fj: fj, ix: &codesearch.Indexer{DB: pool, Jigd: fj.Client}}
}

func (f *fixture) snapshot(t *testing.T, tx uint64) *codesearch.Snapshot {
	t.Helper()
	s, err := codesearch.Walk(context.Background(), f.fj.Client, "jig", tx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) index(t *testing.T, tx uint64) (*codesearch.Snapshot, codesearch.Progress) {
	t.Helper()
	s := f.snapshot(t, tx)
	pr, err := f.ix.Ensure(context.Background(), f.pid, "jig", s)
	if err != nil {
		t.Fatal(err)
	}
	return s, pr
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
	res, err := codesearch.Search(context.Background(), f.pool, codesearch.Request{Project: f.pid, Files: files, Matcher: m, Context: 2})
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

func caseWalkListsEveryFileWithHashAndLastTx(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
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
func caseWalkReusesUntouchedFolders(t *testing.T, pool *pgxpool.Pool) {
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

func caseIndexOmitsBinaryMinifiedAndReportsThem(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
	_, pr := f.index(t, 1)
	if !pr.Done() || pr.Omitted.Binary != 1 || pr.Omitted.Minified != 1 || pr.Omitted.Large != 0 {
		t.Fatalf("progreso %+v", pr)
	}
	var n int
	_ = f.pool.QueryRow(context.Background(), `SELECT count(*) FROM code_file WHERE content IS NOT NULL`).Scan(&n)
	if n != 7 {
		t.Errorf("contenidos indexados = %d, se esperaban 7", n)
	}
}

func caseIndexIsByContentAndIncremental(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
	f.index(t, 1)
	before := f.fj.Contents()
	_, pr := f.index(t, 2)
	if !pr.Done() {
		t.Fatalf("%+v", pr)
	}
	// de @1 a @2 solo cambiaron a.go y nuevo.go: solo esos dos contenidos se piden a jigd
	if got := f.fj.Contents() - before; got != 2 {
		t.Errorf("lecturas de contenido al pasar a @2 = %d, se esperaban 2", got)
	}
	// un tercer pase no lee nada
	before = f.fj.Contents()
	f.index(t, 2)
	if got := f.fj.Contents() - before; got != 0 {
		t.Errorf("un árbol ya indexado no debe leer nada, leyó %d", got)
	}
}

func caseIndexLargeFilesAreSkippedWithoutReading(t *testing.T, pool *pgxpool.Pool) {
	big := strings.Repeat("linea de texto normal\n", 60000) // > 1 MiB
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Files: map[string]string{"grande.txt": big, "a.txt": "hola\n"}}}})
	pid := newProject(t, pool)
	ix := &codesearch.Indexer{DB: pool, Jigd: fj.Client}
	s, err := codesearch.Walk(context.Background(), fj.Client, "jig", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := ix.Ensure(context.Background(), pid, "jig", s)
	if err != nil || !pr.Done() || pr.Omitted.Large != 1 {
		t.Fatalf("%+v %v", pr, err)
	}
	if got := fj.Contents(); got != 1 || fj.Calls("cat") != 0 {
		t.Errorf("solo a.txt se lee: lecturas = %d", got)
	}
}

func caseSearchLiteralCaseWordAndRegex(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
	s, _ := f.index(t, 2)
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

func caseSearchFiltersAndOldTx(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
	s2, _ := f.index(t, 2)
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
	// @1 ya estaba indexado como parte de @2 (mismos hashes): su búsqueda ve el contenido de entonces
	s1, pr := f.index(t, 1)
	if !pr.Done() {
		t.Fatalf("%+v", pr)
	}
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

func caseSearchCutsAtMaxMatches(t *testing.T, pool *pgxpool.Pool) {
	files := map[string]string{}
	for i := 0; i < 30; i++ {
		files[fmt.Sprintf("d/f%02d.txt", i)] = strings.Repeat("aguja en el pajar\n", 100) // 100 coincidencias cada una
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Files: files}}})
	pid := newProject(t, pool)
	ix := &codesearch.Indexer{DB: pool, Jigd: fj.Client}
	s, _ := codesearch.Walk(context.Background(), fj.Client, "jig", 1, nil)
	// 30 archivos iguales comparten hash: se indexan una vez pero cuentan por ruta
	if _, err := ix.Ensure(context.Background(), pid, "jig", s); err != nil {
		t.Fatal(err)
	}
	m, _ := codesearch.Compile(codesearch.Options{Pattern: "aguja"})
	res, err := codesearch.Search(context.Background(), pool, codesearch.Request{Project: pid, Files: s.Files, Matcher: m, Context: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Cut || res.Lines != 1000 || len(res.Files) != 10 {
		t.Fatalf("Cut=%v Lines=%d Files=%d", res.Cut, res.Lines, len(res.Files))
	}
}

// El índice de trigramas solo preselecciona: nunca puede dejar fuera un archivo que el motor de Go sí daría por bueno.
func casePreselectionNeverLosesAMatch(t *testing.T, pool *pgxpool.Pool) {
	pid := newProject(t, pool)
	ctx := context.Background()
	corpus := map[string]string{
		"a": "func Servidor() {}\nvar x = 100%_listo\n",
		"b": "FUNC SERVIDOR\nclass Foo_Bar { }\n",
		"c": "ñandú y ÑANDÚ y Ñandú\n",
		"d": "a\\b\\c back\\slash 50% de 'descuento'\n",
		"e": "TODO: arreglar\nFIXME(luis): otra cosa\n",
		"f": "İstanbul ıspanak STRASSE straße\n",
		"g": "tabs\tseparados\ty   espacios\n",
	}
	for h, c := range corpus {
		cc := c
		if _, err := pool.Exec(ctx, `INSERT INTO code_file (project_id, hash, content, size) VALUES ($1, $2, $3, $4)`, pid, h, cc, len(cc)); err != nil {
			t.Fatal(err)
		}
	}
	var hashes []string
	var files []codesearch.File
	for h := range corpus {
		hashes = append(hashes, h)
		files = append(files, codesearch.File{Path: h, Hash: h})
	}
	patterns := []struct {
		o codesearch.Options
	}{
		{codesearch.Options{Pattern: "servidor"}},
		{codesearch.Options{Pattern: "Servidor", CaseSensitive: true}},
		{codesearch.Options{Pattern: "100%_listo", CaseSensitive: true}},
		{codesearch.Options{Pattern: "100%_listo"}},
		{codesearch.Options{Pattern: "foo_bar"}},
		{codesearch.Options{Pattern: "ñandú"}},
		{codesearch.Options{Pattern: "ÑANDÚ", CaseSensitive: true}},
		{codesearch.Options{Pattern: `a\b\c`, CaseSensitive: true}},
		{codesearch.Options{Pattern: "50% de"}},
		{codesearch.Options{Pattern: "'descuento'"}},
		{codesearch.Options{Pattern: `(?:TODO|FIXME)\b`, Regex: true, CaseSensitive: true}},
		{codesearch.Options{Pattern: `todo|fixme`, Regex: true}},
		{codesearch.Options{Pattern: `class\s+\w+_\w+`, Regex: true, CaseSensitive: true}},
		{codesearch.Options{Pattern: `fu.c\s+serv`, Regex: true}},
		{codesearch.Options{Pattern: `strasse`}},
		{codesearch.Options{Pattern: `istanbul`}},
		{codesearch.Options{Pattern: `tabs\tsepa`, Regex: true, CaseSensitive: true}},
		{codesearch.Options{Pattern: `y {3}espacios`, Regex: true, CaseSensitive: true}},
		{codesearch.Options{Pattern: `[a-c]\\[a-c]`, Regex: true, CaseSensitive: true}},
		{codesearch.Options{Pattern: `\x{f1}and`, Regex: true, CaseSensitive: true}},
	}
	for _, p := range patterns {
		m, err := codesearch.Compile(p.o)
		if err != nil {
			t.Fatalf("%+v: %v", p.o, err)
		}
		res, err := codesearch.Search(ctx, pool, codesearch.Request{Project: pid, Files: files, Matcher: m, Context: 0})
		if err != nil {
			t.Fatalf("%+v: %v", p.o, err)
		}
		got := map[string]bool{}
		for _, f := range res.Files {
			got[f.Hash] = true
		}
		for h, c := range corpus {
			if codesearch.Find(m, c, 0) != nil && !got[h] {
				t.Errorf("%+v: el archivo %q coincide en Go pero la preselección lo dejó fuera", p.o, h)
			}
			if codesearch.Find(m, c, 0) == nil && got[h] {
				t.Errorf("%+v: el archivo %q no coincide en Go y aun así salió", p.o, h)
			}
		}
	}
}

// rows cuenta las filas del índice de un proyecto y el texto que guardan.
func rows(t *testing.T, pool *pgxpool.Pool, project uuid.UUID) (n, text int64) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `SELECT count(*), coalesce(sum(size) FILTER (WHERE content IS NOT NULL), 0)::bigint
		FROM code_file WHERE project_id = $1`, project).Scan(&n, &text); err != nil {
		t.Fatal(err)
	}
	return n, text
}

// age hace como si hubieran pasado horas: lo que está fuera de la punta lleva así dos.
func age(t *testing.T, pool *pgxpool.Pool, project uuid.UUID) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `UPDATE code_file SET off_tip_at = now() - interval '2 hours'
		WHERE project_id = $1 AND off_tip_at IS NOT NULL`, project); err != nil {
		t.Fatal(err)
	}
}

func caseSweepKeepsTipAndRecentAndStaysInItsProject(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()
	f, other := newFixture(t, pool), newFixture(t, pool) // los dos proyectos repiten los mismos hashes
	f.index(t, 1)
	other.index(t, 1)
	tip, _ := f.index(t, 2)
	before, _ := rows(t, pool, f.pid)
	theirs, _ := rows(t, pool, other.pid)

	// recién vistos: la versión anterior de a.go todavía no se borra
	if n, err := f.ix.Sweep(ctx, f.pid, tip); err != nil || n != 0 {
		t.Fatalf("no debe borrar nada reciente: %d %v", n, err)
	}
	age(t, pool, f.pid)
	age(t, pool, other.pid)
	if due, err := f.ix.SweepDue(ctx, f.pid, tip.Tx); err != nil || !due {
		t.Fatalf("con filas vencidas toca limpiar: %v %v", due, err)
	}
	// de @1 a @2 solo dejó de usarse el a.go viejo: los contenidos compartidos se quedan
	if n, err := f.ix.Sweep(ctx, f.pid, tip); err != nil || n != 1 {
		t.Fatalf("limpieza: %d %v", n, err)
	}
	if got, _ := rows(t, pool, f.pid); got != before-1 {
		t.Errorf("filas = %d, se esperaban %d", got, before-1)
	}
	if got, _ := rows(t, pool, other.pid); got != theirs {
		t.Errorf("la limpieza tocó otro proyecto: %d filas, había %d", got, theirs)
	}
	if n, err := f.ix.Sweep(ctx, f.pid, tip); err != nil || n != 0 {
		t.Fatalf("repetirla no borra más: %d %v", n, err)
	}
	if due, err := f.ix.SweepDue(ctx, f.pid, tip.Tx); err != nil || due {
		t.Fatalf("ya está limpio: %v %v", due, err)
	}
	// buscar en @1 sin rehacer el índice dice que faltó un archivo; rehacerlo desde jigd lo recupera
	old := f.snapshot(t, 1)
	if r := f.search(t, old, codesearch.Options{Pattern: "no está en ninguno"}, codesearch.Filters{}); r.Unindexed != 1 {
		t.Errorf("sin buscar = %d, se esperaba 1", r.Unindexed)
	}
	f.index(t, 1)
	if r := f.search(t, old, codesearch.Options{Pattern: "no está en ninguno"}, codesearch.Filters{}); r.Unindexed != 0 {
		t.Errorf("tras reindexar quedan %d sin buscar", r.Unindexed)
	}
}

func caseProjectLimitLeavesOutTheLargestAndSaysSo(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()
	f := newFixture(t, pool)
	f.ix.MaxBytes = 100
	s, pr := f.index(t, 2)
	if !pr.Done() || pr.Left == 0 {
		t.Fatalf("debía dejar contenidos fuera sin quedarse a medias: %+v", pr)
	}
	if _, text := rows(t, pool, f.pid); text > 100 {
		t.Errorf("texto guardado = %d, tope 100", text)
	}
	if r := f.search(t, s, codesearch.Options{Pattern: "no está en ninguno"}, codesearch.Filters{}); r.Unindexed == 0 {
		t.Error("la búsqueda no dice que dejó archivos sin mirar")
	}
	// con el tope bajado después de indexar, la limpieza lo recorta
	f.ix.MaxBytes = 50
	if due, err := f.ix.SweepDue(ctx, f.pid, s.Tx); err != nil || !due {
		t.Fatalf("pasado el tope toca limpiar: %v %v", due, err)
	}
	if _, err := f.ix.Sweep(ctx, f.pid, s); err != nil {
		t.Fatal(err)
	}
	if _, text := rows(t, pool, f.pid); text > 50 {
		t.Errorf("texto guardado = %d, tope 50", text)
	}
}

func caseTipDisplacesWhatItNoLongerUses(t *testing.T, pool *pgxpool.Pool) {
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Files: map[string]string{"a.txt": strings.Repeat("a", 90)}},
		{Agent: "ana", Files: map[string]string{"a.txt": strings.Repeat("b", 90)}},
	}})
	pid := newProject(t, pool)
	ix := &codesearch.Indexer{DB: pool, Jigd: fj.Client, MaxBytes: 100}
	for tx, want := range []struct {
		tip  bool
		left int
	}{{false, 0}, {false, 1}, {true, 0}} {
		n := uint64(min(tx+1, 2))
		s, err := codesearch.Walk(context.Background(), fj.Client, "jig", n, nil)
		if err != nil {
			t.Fatal(err)
		}
		ix.Tip = want.tip
		pr, err := ix.Ensure(context.Background(), pid, "jig", s)
		if err != nil || pr.Left != want.left {
			t.Fatalf("paso %d: %+v %v", tx, pr, err)
		}
	}
	if n, text := rows(t, pool, pid); n != 1 || text != 90 {
		t.Errorf("quedan %d filas y %d bytes", n, text)
	}
}

func caseEnsureStopsWithContextAndResumes(t *testing.T, pool *pgxpool.Pool) {
	f := newFixture(t, pool)
	s := f.snapshot(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pr, err := f.ix.Ensure(ctx, f.pid, "jig", s)
	if err == nil || pr.Done() {
		t.Fatalf("con el contexto vencido no puede terminar ni darse por listo: %+v %v", pr, err)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel2()
	pr, err = f.ix.Ensure(ctx2, f.pid, "jig", s)
	if err != nil || !pr.Done() {
		t.Fatalf("la siguiente llamada debe terminar: %+v %v", pr, err)
	}
}

func caseMigrationUsesPublicTrigramOpclass(t *testing.T, pool *pgxpool.Pool) {
	var def string
	if err := pool.QueryRow(context.Background(), `SELECT indexdef FROM pg_indexes WHERE indexname = 'code_file_trgm' AND schemaname = current_schema()`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "gin_trgm_ops") || !strings.Contains(def, "USING gin") {
		t.Errorf("índice: %s", def)
	}
}

func caseTotalLimitStopsNewProjectsOnly(t *testing.T, pool *pgxpool.Pool) {
	old := newFixture(t, pool)
	old.index(t, 1)
	var counted int64
	if err := pool.QueryRow(context.Background(), `SELECT text_bytes FROM code_index_state WHERE project_id = $1`, old.pid).Scan(&counted); err != nil {
		t.Fatal(err)
	}
	if _, text := rows(t, pool, old.pid); counted != text || text == 0 {
		t.Fatalf("apuntado = %d, guardado = %d", counted, text)
	}
	f := newFixture(t, pool)
	f.ix.MaxTotal, old.ix.MaxTotal = 1, 1
	s, pr := f.index(t, 1)
	if !pr.Full || !pr.Done() || pr.Left == 0 {
		t.Fatalf("un proyecto nuevo no debe entrar: %+v", pr)
	}
	if n, _ := rows(t, pool, f.pid); n != 0 {
		t.Errorf("guardó %d filas", n)
	}
	if r := f.search(t, s, codesearch.Options{Pattern: "hola"}, codesearch.Filters{}); r.Unindexed == 0 {
		t.Error("la búsqueda no dice que no miró")
	}
	if _, pr = old.index(t, 2); pr.Full || pr.Left != 0 {
		t.Errorf("el que ya estaba debe seguir: %+v", pr)
	}
}

func caseBinariesDoNotUseTheLimit(t *testing.T, pool *pgxpool.Pool) {
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Files: map[string]string{"b.bin": "\x00" + strings.Repeat("x", 49), "t.txt": strings.Repeat("a", 90)}},
	}})
	s, err := codesearch.Walk(context.Background(), fj.Client, "jig", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	ix := &codesearch.Indexer{DB: pool, Jigd: fj.Client, MaxBytes: 100}
	pr, err := ix.Ensure(context.Background(), newProject(t, pool), "jig", s)
	if err != nil || pr.Left != 0 || pr.Omitted.Binary != 1 {
		t.Fatalf("el binario no ocupa sitio: %+v %v", pr, err)
	}
}

func caseEnsureRenewsWhatIsInUse(t *testing.T, pool *pgxpool.Pool) {
	ctx := context.Background()
	f := newFixture(t, pool)
	f.index(t, 1)
	if _, err := pool.Exec(ctx, `UPDATE code_file SET off_tip_at = now() - interval '20 minutes' WHERE project_id = $1`, f.pid); err != nil {
		t.Fatal(err)
	}
	f.index(t, 1)
	var stale int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM code_file WHERE project_id = $1 AND off_tip_at < now() - interval '10 minutes'`, f.pid).Scan(&stale); err != nil || stale != 0 {
		t.Errorf("sin renovar: %d %v", stale, err)
	}
}

// spy cuenta las veces que se manda a la base una lista larga de huellas y puede hacer que todo falle desde una llamada, como
// cuando el proceso se corta.
type spy struct {
	codesearch.DB
	mu           sync.Mutex
	calls, lists int
	cut          int // falla desde la llamada cut+1; negativo: no falla
}

var errCut = errors.New("cortado")

func (s *spy) call(args []any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cut >= 0 && s.calls >= s.cut {
		return errCut
	}
	s.calls++
	for _, a := range args {
		if l, ok := a.([]string); ok && len(l) >= 10 {
			s.lists++
		}
	}
	return nil
}

func (s *spy) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if err := s.call(args); err != nil {
		return pgconn.CommandTag{}, err
	}
	return s.DB.Exec(ctx, sql, args...)
}

func (s *spy) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if err := s.call(args); err != nil {
		return nil, err
	}
	return s.DB.Query(ctx, sql, args...)
}

func (s *spy) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if err := s.call(args); err != nil {
		return cutRow{err}
	}
	return s.DB.QueryRow(ctx, sql, args...)
}

type cutRow struct{ err error }

func (r cutRow) Scan(...any) error { return r.err }

// writes da la versión de cada fila del índice de un proyecto: una fila escrita cambia de xmin.
func writes(t *testing.T, pool *pgxpool.Pool, project uuid.UUID) map[string]string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT hash, xmin::text FROM code_file WHERE project_id = $1`, project)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	var h, v string
	if _, err := pgx.ForEachRow(rows, []any{&h, &v}, func() error { out[h] = v; return nil }); err != nil {
		t.Fatal(err)
	}
	return out
}

func caseOneLineChangeWritesOnlyWhatChanges(t *testing.T, pool *pgxpool.Pool) {
	const files = 40
	v1, v2 := map[string]string{}, map[string]string{}
	for i := range files {
		name := fmt.Sprintf("f%02d.txt", i)
		v1[name] = fmt.Sprintf("archivo %d\n", i)
		v2[name] = v1[name]
	}
	v2["f00.txt"] = "otra línea\n"
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Files: v1}, {Files: v2}}})
	ctx := context.Background()
	pid := newProject(t, pool)
	db := &spy{DB: pool, cut: -1}
	ix := &codesearch.Indexer{DB: db, Jigd: fj.Client, Tip: true}
	// lo que hace el trabajo de la punta
	pass := func(tx uint64) {
		t.Helper()
		s, err := codesearch.Walk(ctx, fj.Client, "jig", tx, nil)
		if err != nil {
			t.Fatal(err)
		}
		due, err := ix.SweepDue(ctx, pid, tx)
		if err == nil && due {
			_, err = ix.Sweep(ctx, pid, s)
		}
		if err != nil {
			t.Fatal(err)
		}
		if pr, err := ix.Ensure(ctx, pid, "jig", s); err != nil || !pr.Done() {
			t.Fatalf("@%d: %+v %v", tx, pr, err)
		}
	}
	written := func(before map[string]string) (n int) {
		for h, v := range writes(t, pool, pid) {
			if before[h] != v {
				n++
			}
		}
		return n
	}
	pass(1)
	if _, err := pool.Exec(ctx, `UPDATE code_file SET last_seen_at = now() - interval '2 hours' WHERE project_id = $1`, pid); err != nil {
		t.Fatal(err)
	}
	before := writes(t, pool, pid)
	db.lists = 0
	pass(2)
	// la fila nueva y la que salió de la punta, que aún no se borra
	if n := written(before); n != 2 || len(writes(t, pool, pid)) != files+1 {
		t.Errorf("filas escritas = %d (esperadas 2), filas = %d", n, len(writes(t, pool, pid)))
	}
	// la lista de huellas: una vez para saber cuáles hay y otra para la limpieza
	if db.lists != 2 {
		t.Errorf("listas de huellas mandadas = %d, se esperaban 2", db.lists)
	}
	before = writes(t, pool, pid)
	pass(2)
	if n := written(before); n != 0 {
		t.Errorf("sin cambios se escribieron %d filas", n)
	}
}

func caseInterruptedSweepLosesNothing(t *testing.T, pool *pgxpool.Pool) {
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Files: map[string]string{"a.txt": "uno", "b.txt": "dos"}},
		{Files: map[string]string{"a.txt": "uno bis", "b.txt": "dos"}},
		{Files: map[string]string{"a.txt": "uno bis", "b.txt": "dos bis"}},
	}})
	ctx := context.Background()
	pid := newProject(t, pool)
	db := &spy{DB: pool, cut: -1}
	ix := &codesearch.Indexer{DB: db, Jigd: fj.Client, Tip: true}
	var snaps []*codesearch.Snapshot
	for tx := uint64(1); tx <= 3; tx++ {
		s, err := codesearch.Walk(ctx, fj.Client, "jig", tx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ix.Ensure(ctx, pid, "jig", s); err != nil {
			t.Fatal(err)
		}
		snaps = append(snaps, s)
	}
	// como recién migrada: nada tiene marca, así que la primera limpieza no borra aunque las filas sean viejas
	if _, err := pool.Exec(ctx, `UPDATE code_file SET last_seen_at = now() - interval '2 hours' WHERE project_id = $1`, pid); err != nil {
		t.Fatal(err)
	}
	if n, err := ix.Sweep(ctx, pid, snaps[2]); err != nil || n != 0 {
		t.Fatalf("primera limpieza: %d %v", n, err)
	}
	age(t, pool, pid) // vencen «uno» y «dos»
	ix.Tip = false    // alguien mira @2, donde está «dos»
	if _, err := ix.Ensure(ctx, pid, "jig", snaps[1]); err != nil {
		t.Fatal(err)
	}
	has := func(contents ...string) {
		t.Helper()
		got := writes(t, pool, pid)
		for _, c := range contents {
			if _, ok := got[fakejigd.Hash(c)]; !ok {
				t.Fatalf("llamada %d: se perdió %q", db.cut, c)
			}
		}
	}
	for cut := 0; ; cut++ {
		db.cut, db.calls = cut, 0
		_, err := ix.Sweep(ctx, pid, snaps[2])
		has("uno bis", "dos bis", "dos")
		if err == nil {
			break
		}
		if !errors.Is(err, errCut) || cut > 20 {
			t.Fatalf("llamada %d: %v", cut, err)
		}
	}
	db.cut = -1
	if got := writes(t, pool, pid); len(got) != 3 {
		t.Errorf("quedan %d filas, se esperaban 3", len(got))
	}
	// la punta vuelve a @2: «dos» deja de estar marcado y «dos bis», recién salido, no se borra
	if n, err := ix.Sweep(ctx, pid, snaps[1]); err != nil || n != 0 {
		t.Fatalf("vuelta atrás: %d %v", n, err)
	}
	age(t, pool, pid)
	if n, err := ix.Sweep(ctx, pid, snaps[1]); err != nil || n != 1 {
		t.Fatalf("vencido «dos bis»: %d %v", n, err)
	}
	has("uno bis", "dos")
}

// Todas las pruebas comparten un esquema migrado (migrar cuesta segundos) y cada una crea su propio proyecto.
func TestCodeSearch(t *testing.T) {
	pool := dbtest.Pool(t)
	t.Run("WalkListsEveryFileWithHashAndLastTx", func(t *testing.T) { caseWalkListsEveryFileWithHashAndLastTx(t, pool) })
	t.Run("WalkReusesUntouchedFolders", func(t *testing.T) { caseWalkReusesUntouchedFolders(t, pool) })
	t.Run("IndexOmitsBinaryMinifiedAndReportsThem", func(t *testing.T) { caseIndexOmitsBinaryMinifiedAndReportsThem(t, pool) })
	t.Run("IndexIsByContentAndIncremental", func(t *testing.T) { caseIndexIsByContentAndIncremental(t, pool) })
	t.Run("IndexLargeFilesAreSkippedWithoutReading", func(t *testing.T) { caseIndexLargeFilesAreSkippedWithoutReading(t, pool) })
	t.Run("SearchLiteralCaseWordAndRegex", func(t *testing.T) { caseSearchLiteralCaseWordAndRegex(t, pool) })
	t.Run("SearchFiltersAndOldTx", func(t *testing.T) { caseSearchFiltersAndOldTx(t, pool) })
	t.Run("SearchCutsAtMaxMatches", func(t *testing.T) { caseSearchCutsAtMaxMatches(t, pool) })
	t.Run("PreselectionNeverLosesAMatch", func(t *testing.T) { casePreselectionNeverLosesAMatch(t, pool) })
	t.Run("SweepKeepsTipAndRecentAndStaysInItsProject", func(t *testing.T) { caseSweepKeepsTipAndRecentAndStaysInItsProject(t, pool) })
	t.Run("ProjectLimitLeavesOutTheLargestAndSaysSo", func(t *testing.T) { caseProjectLimitLeavesOutTheLargestAndSaysSo(t, pool) })
	t.Run("TotalLimitStopsNewProjectsOnly", func(t *testing.T) { caseTotalLimitStopsNewProjectsOnly(t, pool) })
	t.Run("BinariesDoNotUseTheLimit", func(t *testing.T) { caseBinariesDoNotUseTheLimit(t, pool) })
	t.Run("EnsureRenewsWhatIsInUse", func(t *testing.T) { caseEnsureRenewsWhatIsInUse(t, pool) })
	t.Run("OneLineChangeWritesOnlyWhatChanges", func(t *testing.T) { caseOneLineChangeWritesOnlyWhatChanges(t, pool) })
	t.Run("InterruptedSweepLosesNothing", func(t *testing.T) { caseInterruptedSweepLosesNothing(t, pool) })
	t.Run("TipDisplacesWhatItNoLongerUses", func(t *testing.T) { caseTipDisplacesWhatItNoLongerUses(t, pool) })
	t.Run("EnsureStopsWithContextAndResumes", func(t *testing.T) { caseEnsureStopsWithContextAndResumes(t, pool) })
	t.Run("MigrationUsesPublicTrigramOpclass", func(t *testing.T) { caseMigrationUsesPublicTrigramOpclass(t, pool) })
}
