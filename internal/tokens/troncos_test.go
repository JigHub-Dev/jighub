package tokens

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestLandPorTroncos(t *testing.T) {
	p := store.Project{JigdProject: "demo"}
	rule := func(r Troncos) ReglaDeTroncos {
		return func(context.Context, authz.Actor, store.Project, time.Time) (*Troncos, error) { return &r, nil }
	}
	broken := func(context.Context, authz.Actor, store.Project, time.Time) (*Troncos, error) {
		return nil, errors.New("sin base")
	}
	knows := func(ok bool, err error) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) { return ok, err }
	}
	list := func(names []string, err error) func(context.Context, string) ([]string, error) {
		return func(context.Context, string) ([]string, error) { return names, err }
	}
	frozen := rule(Troncos{Menos: []string{"v1"}, Motivo: "congelado"})
	trunks := list([]string{"v2", "propuesta/1", "principal", "v1", "MAL"}, nil)

	for _, c := range []struct {
		name string
		e    *Exchanger
		want []string
		why  bool
	}{
		{"sin reglas", &Exchanger{}, []string{"project:demo:land"}, false},
		{"jigd viejo", &Exchanger{Troncos: []ReglaDeTroncos{frozen}, TrunkScope: knows(false, nil), JigTrunks: trunks}, []string{"project:demo:land"}, false},
		{"no se sabe si entiende", &Exchanger{Troncos: []ReglaDeTroncos{frozen}, TrunkScope: knows(false, errors.New("x")), JigTrunks: trunks}, nil, true},
		{"sin lista de troncos", &Exchanger{Troncos: []ReglaDeTroncos{frozen}, TrunkScope: knows(true, nil), JigTrunks: list(nil, errors.New("x"))}, nil, true},
		{"regla que falla", &Exchanger{Troncos: []ReglaDeTroncos{broken}, TrunkScope: knows(true, nil)}, nil, true},
		{"un tronco congelado", &Exchanger{Troncos: []ReglaDeTroncos{frozen}, TrunkScope: knows(true, nil), JigTrunks: trunks},
			[]string{"project:demo:land:principal", "project:demo:land:v2", "project:demo:land:propuesta/1"}, true},
		{"agente y congelación", &Exchanger{Troncos: []ReglaDeTroncos{rule(Troncos{Solo: []string{"v1", "v2"}}), frozen}, TrunkScope: knows(true, nil)},
			[]string{"project:demo:land:v2"}, true},
		{"no queda ninguno", &Exchanger{Troncos: []ReglaDeTroncos{rule(Troncos{Solo: []string{"v1"}}), frozen}, TrunkScope: knows(true, nil)}, nil, true},
	} {
		c.e.now = time.Now
		got, why := c.e.landScopes(context.Background(), authz.Actor{}, p, nil)
		if !slices.Equal(got, c.want) || (why != nil) != c.why {
			t.Errorf("%s: %v %+v", c.name, got, why)
		}
	}
}

func TestLandPorTroncosTieneTope(t *testing.T) {
	var names []string
	for i := range MaxTrunkScopes + 5 {
		names = append(names, fmt.Sprintf("t%02d", i))
	}
	e := Exchanger{now: time.Now, TrunkScope: func(context.Context) (bool, error) { return true, nil },
		JigTrunks: func(context.Context, string) ([]string, error) { return names, nil },
		Troncos: []ReglaDeTroncos{func(context.Context, authz.Actor, store.Project, time.Time) (*Troncos, error) {
			return &Troncos{Menos: []string{"otro"}, Motivo: "congelado."}, nil
		}}}
	got, why := e.landScopes(context.Background(), authz.Actor{}, store.Project{JigdProject: "demo"}, nil)
	if len(got) != MaxTrunkScopes || why == nil || !strings.Contains(why.Motivo, "5 quedan fuera") {
		t.Fatalf("%d %+v", len(got), why)
	}
}

func TestUnaVentanaQueDejaLasPropuestas(t *testing.T) {
	freeze := &Veto{Motivo: "congelado.", DejaPropuestas: true}
	stops := func(context.Context, authz.Actor, store.Project, time.Time) (*Veto, error) { return freeze, nil }
	closes := func(context.Context, authz.Actor, store.Project, time.Time) (*Veto, error) {
		return &Veto{Motivo: "fuera de horario"}, nil
	}
	e := Exchanger{now: time.Now, Frenos: []Freno{stops},
		TrunkScope: func(context.Context) (bool, error) { return true, nil },
		JigTrunks: func(context.Context, string) ([]string, error) {
			return []string{"principal", "v1", "propuesta/1", "propuesta/2-r2"}, nil
		}}
	p := store.Project{JigdProject: "demo"}
	ctx := context.Background()

	if v := e.PuedeEntrar(ctx, authz.Actor{}, p); v == nil {
		t.Fatal("la web y la API siguen cerradas")
	}
	closed, proposals := e.puertaDelToken(ctx, authz.Actor{}, p)
	if closed || proposals == nil {
		t.Fatalf("token: %v %+v", closed, proposals)
	}
	got, why := e.landScopes(ctx, authz.Actor{}, p, proposals)
	if want := []string{"project:demo:land:propuesta/1", "project:demo:land:propuesta/2-r2"}; !slices.Equal(got, want) || why == nil {
		t.Fatalf("%v %+v", got, why)
	}
	// Sin `land:<tronco>` no hay forma de dar solo las propuestas: no va ninguno.
	e.TrunkScope = func(context.Context) (bool, error) { return false, nil }
	if got, why := e.landScopes(ctx, authz.Actor{}, p, proposals); got != nil || why == nil {
		t.Fatalf("jigd sin alcance por tronco: %v %+v", got, why)
	}
	// Otro freno que lo cierra todo manda.
	e.Frenos = []Freno{stops, closes}
	if closed, _ := e.puertaDelToken(ctx, authz.Actor{}, p); !closed {
		t.Fatal("el horario cierra también las propuestas")
	}
}

func TestPedirLandConUnTronco(t *testing.T) {
	allowed := []string{"project:demo:land:v1", "project:demo:read", "project:otro:land"}
	for requested, want := range map[string][]string{
		"project:demo:land":    {"project:demo:land:v1"},
		"project:demo:land:v1": {"project:demo:land:v1"},
		"project:otro:land:v9": {"project:otro:land:v9"},
	} {
		if got, err := narrow(allowed, requested); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", requested, got, err)
		}
	}
	for _, requested := range []string{"project:demo:land:v2", "all:land"} {
		if got, err := narrow(allowed, requested); err == nil {
			t.Errorf("%s: %v", requested, got)
		}
	}
}

func TestParseAgentTrunks(t *testing.T) {
	got, err := ParseAgentTrunks(" principal,v1\r\nv1 ")
	if err != nil || !slices.Equal(got, []string{"principal", "v1"}) {
		t.Fatal(got, err)
	}
	if got, err := ParseAgentTrunks("  "); got != nil || err != nil {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"V1", "a:b", strings.Repeat("a", 65)} {
		if _, err := ParseAgentTrunks(bad); err == nil {
			t.Error(bad)
		}
	}
}
