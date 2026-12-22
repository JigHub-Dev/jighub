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
	for _, ext := range []string{".h", ".go", ".c", ".md"} {
		Language("x" + ext) // la primera vez por extensión no es cosa de este filtro
	}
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
