package codesearch

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

// countLookups cuenta las veces que se busca un lenguaje en chroma mientras dura la prueba.
func countLookups(t *testing.T) *int {
	t.Helper()
	n, old := new(int), findLexer
	findLexer = func(s string) chroma.Lexer { *n++; return old(s) }
	t.Cleanup(func() { findLexer = old })
	return n
}

// Diez veces el mismo lenguaje sobre cien mil rutas: una búsqueda en chroma y por ruta casi nada. Antes era una por filtro y ruta
// (un millón, a milisegundos cada una).
func TestLanguageFiltersResolveOnce(t *testing.T) {
	const paths = 100_000
	all := make([]File, paths)
	for i := range all {
		ext := []string{".h", ".go", ".c", ".md"}[i%4]
		all[i] = File{Path: "src/pkg" + strconv.Itoa(i%100) + "/f" + strconv.Itoa(i) + ext}
	}
	Language("x.c") // armar la tabla de patrones no es cosa de este filtro
	_, f := ParseQuery("x" + strings.Repeat(" lenguaje:h", 10))
	if len(f.Langs) != 1 || f.TooBig {
		t.Fatalf("sin repetidos: %+v", f)
	}
	lookups := countLookups(t)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	files, _, err := Select(context.Background(), f, all)
	runtime.ReadMemStats(&after)
	if err != nil || len(files) != paths/2 {
		t.Fatalf("`.h` y `.c` son C: %d archivos, %v", len(files), err)
	}
	if *lookups != 1 {
		t.Errorf("%d búsquedas de lenguaje, esperaba 1", *lookups)
	}
	if n := after.Mallocs - before.Mallocs; n > 2*paths {
		t.Errorf("filtrar %d rutas hizo %d asignaciones", paths, n)
	}
}

// Un árbol con miles de extensiones y nombres que no se han visto nunca se filtra dentro del plazo.
func TestLanguageFilterOnNewNamesFitsDeadline(t *testing.T) {
	all := make([]File, 90_000)
	for i := range all {
		all[i] = File{Path: "d/f" + strconv.Itoa(i) + ".e" + strconv.Itoa(i%2000)}
		if i%3 == 0 {
			all[i] = File{Path: "d/n" + strconv.Itoa(i)}
		}
	}
	all = append(all, File{Path: "d/a.c"})
	files, _, err := Select(context.Background(), Filters{Langs: []string{"c"}}, all)
	if err != nil || len(files) != 1 {
		t.Fatalf("%d archivos, %v", len(files), err)
	}
}

// El lenguaje es el de cada nombre: otro con la misma extensión visto antes no lo cambia.
func TestLanguageDoesNotDependOnOrder(t *testing.T) {
	all := []File{{Path: "a/notas.txt"}, {Path: "a/CMakeLists.txt"}, {Path: "a/x.c"}, {Path: "a/x.C"}}
	files, _, err := Select(context.Background(), Filters{Langs: []string{"cmake", "c++"}}, all)
	var got []string
	for _, f := range files {
		got = append(got, f.Path)
	}
	if err != nil || strings.Join(got, " ") != "a/CMakeLists.txt a/x.C" {
		t.Fatalf("%q, %v", got, err)
	}
}

// Sin hueco no se busca ningún lenguaje, y un nombre larguísimo no se busca nunca.
func TestLanguageFiltersCostNothingWhenRefused(t *testing.T) {
	lookups := countLookups(t)
	ana := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	who, _, _ := tope.Who(ana)
	charge(who, time.Now().Add(-budgetTime), time.Now())
	ctx := Enter(ana)
	defer Leave(ctx)
	_, f := ParseQuery("x lenguaje:klingon lenguaje:h")
	if _, _, err := Select(ctx, f, []File{{Path: "a.h"}}); !errors.Is(err, ErrQuota) || *lookups != 0 {
		t.Errorf("sin cuota: %v tras %d búsquedas", err, *lookups)
	}
	_, f = ParseQuery("x lenguaje:" + strings.Repeat("a", 900))
	var unk *UnknownLangError
	if _, _, err := Select(context.Background(), f, nil); !errors.As(err, &unk) || *lookups != 0 {
		t.Errorf("nombre enorme: %v tras %d búsquedas", err, *lookups)
	}
}

// Filtrar y buscar gastan del mismo plazo.
func TestFilterSharesSearchDeadline(t *testing.T) {
	ctx := Enter(authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} }))
	defer Leave(ctx)
	if timeLeft(ctx) != maxSearchTime {
		t.Fatal("recién entrado queda el plazo entero")
	}
	if _, _, err := Select(ctx, Filters{Langs: []string{"go"}}, []File{{Path: "a.go"}}); err != nil {
		t.Fatal(err)
	}
	if timeLeft(ctx) >= maxSearchTime {
		t.Error("lo que tardó en filtrar sale del plazo")
	}
	h := ctx.Value(heldKey{}).(*held)
	h.worked.Store(int64(maxSearchTime))
	if _, _, err := Select(ctx, Filters{Langs: []string{"go"}}, []File{{Path: "a.go"}}); !errors.Is(err, ErrSlowFilter) {
		t.Errorf("sin plazo no se filtra: %v", err)
	}
}

// El ruido es por carpetas enteras, en la raíz o dentro; fixtures solo dentro de otra.
func TestNoiseByWholeFolder(t *testing.T) {
	for p, want := range map[string]bool{
		"dist/a": true, "a/dist/b": true, "Vendor/x": true, "a/b/node_modules/c": true, "a/fixtures/b": true, "/fixtures/b": true,
		"fixtures/b": false, "a/dist": false, "mydist/a": false, "a/vendors/b": false, "vendor": false, "": false, "go.sum": true,
	} {
		if IsNoise(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
}
