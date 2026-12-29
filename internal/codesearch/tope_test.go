package codesearch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

// Ataque: una expresión que compila en un programa enorme.
func TestSearchAttackPatterns(t *testing.T) {
	var se *SyntaxError
	for _, p := range []string{`(\w{100}\s{9}){9}(x{900}){1}`, `(?:.*){300}\x00|.`, `(a{100}){10}`} {
		if _, err := Compile(Options{Pattern: p, Regex: true}); !errors.As(err, &se) {
			t.Fatalf("debía rechazar %q: %v", p, err)
		}
	}
	if _, err := Compile(Options{Pattern: strings.Repeat("A", MaxPattern)}); err != nil {
		t.Fatalf("un texto literal largo se sigue buscando: %v", err)
	}
}

// Cada persona tiene un tiempo de búsqueda por rato.
func TestSearchBudget(t *testing.T) {
	who, now := uuid.New(), time.Now()
	charge(who, now.Add(-budgetTime), now)
	if !overBudget(who, now) {
		t.Fatal("ya gastó lo suyo")
	}
	if overBudget(uuid.New(), now) || overBudget(who, now.Add(2*budgetWindow)) {
		t.Fatal("otra persona, u otro rato, sí pueden buscar")
	}
}

// Ataque: cientos de comodines contra cada ruta del árbol.
func TestSearchAttackFilters(t *testing.T) {
	if _, f := ParseQuery("x ruta:" + strings.Repeat("*?", 500)); !f.TooBig || len(f.Paths) != 0 {
		t.Fatalf("sin tope de comodines: %+v", f)
	}
	if _, f := ParseQuery("x" + strings.Repeat(" ruta:a*", 200)); !f.TooBig || len(f.Paths) != maxFilters {
		t.Fatalf("sin tope de filtros: %d", len(f.Paths))
	}
	_, f := ParseQuery("x" + strings.Repeat(" ruta:*?*?*?*?zz", maxFilters))
	all := make([]File, 200_000)
	for i := range all {
		all[i].Path = strings.Repeat("abc/", 40) + "zzzz.go"
	}
	start := time.Now()
	_, _, err := Select(context.Background(), f, all)
	if d := time.Since(start); d > maxFilterTime+time.Second || (err != nil && !errors.Is(err, ErrSlowFilter)) {
		t.Fatalf("tardó %s: %v", d, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Select(ctx, Filters{}, all); !errors.Is(err, context.Canceled) {
		t.Fatalf("sin mirar el contexto: %v", err)
	}
}

// Ataque: pocas identidades llenan los huecos y la cola. Sobra quien no cabe (al momento), y la cuota se vuelve a mirar tras esperar.
func TestSearchQueue(t *testing.T) {
	oldSlots, oldMax := searchSlots, maxWaiting
	defer func() { searchSlots, maxWaiting = oldSlots, oldMax }()
	searchSlots, maxWaiting = tope.New(1, 1, 5*time.Second), 1
	as := func(id uuid.UUID) context.Context {
		return authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: id} })
	}
	first := Enter(as(uuid.New()))
	defer Leave(first)
	if err := Refused(first); err != nil {
		t.Fatal(err)
	}
	second := uuid.New()
	got := make(chan context.Context)
	go func() { got <- Enter(as(second)) }()
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		waiting.Lock()
		n := waiting.n
		waiting.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("el segundo no llegó a la cola")
		}
	}
	start := time.Now()
	third := Enter(as(uuid.New()))
	defer Leave(third)
	if err := Refused(third); !errors.Is(err, ErrBusy) || time.Since(start) > time.Second {
		t.Fatalf("con la cola llena: %v tras %s", err, time.Since(start))
	}
	charge(second, time.Now().Add(-budgetTime), time.Now()) // gasta su cuota mientras espera
	Leave(first)
	waited := <-got
	defer Leave(waited)
	if err := Refused(waited); !errors.Is(err, ErrQuota) {
		t.Fatalf("tras esperar, sin cuota: %v", err)
	}
	// El hueco quedó libre, y con el de Enter no se pide otro.
	mine := Enter(as(uuid.New()))
	defer Leave(mine)
	done, err := turn(mine)
	if Refused(mine) != nil || err != nil {
		t.Fatal(Refused(mine), err)
	}
	done()
}

// La negativa por tiempo gastado dice cuánto cabe y cuánto falta.
func TestSearchBudgetSaysHowLong(t *testing.T) {
	who, now := uuid.New(), time.Now()
	charge(who, now.Add(-budgetTime), now)
	d := budgetWait(who, now)
	if d <= 0 || d > budgetWindow {
		t.Fatalf("espera: %v", d)
	}
	var err error = overTime{d}
	if !errors.Is(err, ErrQuota) || tope.RetryIn(err) != d {
		t.Fatalf("%v: %v", err, tope.RetryIn(err))
	}
	if hint := QuotaHint(err); !strings.Contains(hint, "30 s de búsqueda por minuto") || !strings.Contains(hint, "dentro de "+tope.Wait(d)) {
		t.Fatal(hint)
	}
}
