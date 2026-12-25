package trunks_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// hop es un injerto de `from@a..b` como `to@k`.
func hop(from string, a, b uint64, to string, k uint64) trunks.Graft {
	return trunks.Graft{FromTrunk: from, FromTx: a, FromTo: b, ToTrunk: to, ToTx: k}
}

func version(name, origin string, at uint64, out ...trunks.Graft) trunks.Trunk {
	return trunks.Trunk{Name: name, OriginTrunk: origin, OriginTx: at, GraftsOut: out}
}

func TestChain(t *testing.T) {
	const p = "principal"
	base := func(out ...trunks.Graft) trunks.Trunk {
		return trunks.Trunk{Name: p, Principal: true, GraftsOut: out}
	}
	for name, c := range map[string]struct {
		ts      []trunks.Trunk
		reverts map[string]map[uint64][]uint64
		tx      uint64
		want    map[string]trunks.Presence
	}{
		"en cadena": {
			ts: []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 2, 2, "v2", 3)), version("v2", p, 4)},
			tx: 6, want: map[string]trunks.Presence{"v1": {As: 2}, "v2": {As: 3}},
		},
		"lo otro de v1 no lo arrastra": {
			ts: []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 3, 9, "v2", 3), hop("v1", 1, 1, "v2", 4)), version("v2", p, 4)},
			tx: 6, want: map[string]trunks.Presence{"v1": {As: 2}},
		},
		"ciclo entre versiones": {
			ts: []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 2, 2, "v2", 3)),
				version("v2", p, 4, hop("v2", 3, 3, "v1", 7), hop("v2", 3, 3, p, 8))},
			tx: 6, want: map[string]trunks.Presence{"v1": {As: 2}, "v2": {As: 3}},
		},
		"nacido de la versión, antes y después": {
			ts: []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5), version("v1.1", "v1", 2), version("v1.0", "v1", 1),
				version("v1.1.1", "v1.1", 1)},
			tx:   6,
			want: map[string]trunks.Presence{"v1": {As: 2}, "v1.1": {BornFrom: 2, BornTrunk: "v1"}, "v1.1.1": {BornFrom: 1, BornTrunk: "v1.1"}},
		},
		"llegó a principal desde v1 en un tramo y siguió a v2 en dos injertos": {
			ts: []trunks.Trunk{base(), version("v1", p, 5, hop("v1", 1, 2, p, 9), hop("v1", 1, 1, "v2", 1), hop("v1", 2, 2, "v2", 2)),
				version("v2", p, 4)},
			tx: 9, want: map[string]trunks.Presence{"v1": {CameFrom: true}, "v2": {As: 2}},
		},
		"a v2 solo pasó medio tramo": {
			ts: []trunks.Trunk{base(), version("v1", p, 5, hop("v1", 1, 2, p, 9), hop("v1", 1, 1, "v2", 1)), version("v2", p, 4)},
			tx: 9, want: map[string]trunks.Presence{"v1": {CameFrom: true}},
		},
		"v1 lo revirtió; lo que v2 ya se había llevado sigue": {
			ts:      []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 2, 2, "v2", 3)), version("v2", p, 4)},
			reverts: map[string]map[uint64][]uint64{"v1": {2: {4}}},
			tx:      6, want: map[string]trunks.Presence{"v2": {As: 3}},
		},
		"la reversión va en el mismo tramo": {
			ts:      []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 1, 4, "v2", 3)), version("v2", p, 4)},
			reverts: map[string]map[uint64][]uint64{"v1": {2: {4}}},
			tx:      6, want: map[string]trunks.Presence{},
		},
		"la reversión se llevó aparte": {
			ts: []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5, hop("v1", 2, 2, "v2", 3), hop("v1", 4, 4, "v2", 5)),
				version("v2", p, 4)},
			reverts: map[string]map[uint64][]uint64{"v1": {2: {4}}},
			tx:      6, want: map[string]trunks.Presence{},
		},
		"la reversión revertida lo devuelve": {
			ts:      []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5)},
			reverts: map[string]map[uint64][]uint64{"v1": {2: {4}, 4: {5}}},
			tx:      6, want: map[string]trunks.Presence{"v1": {As: 2}},
		},
		"nacido después de la reversión": {
			ts:      []trunks.Trunk{base(hop(p, 6, 6, "v1", 2)), version("v1", p, 5), version("antes", "v1", 3), version("después", "v1", 4)},
			reverts: map[string]map[uint64][]uint64{"v1": {2: {4}}},
			tx:      6, want: map[string]trunks.Presence{"antes": {BornFrom: 3, BornTrunk: "v1"}},
		},
	} {
		got, err := trunks.NewChain(c.ts, func(_ context.Context, trunk string) (map[uint64][]uint64, error) {
			return c.reverts[trunk], nil
		}).Where(context.Background(), c.tx)
		if err != nil || !maps.Equal(got, c.want) {
			t.Errorf("%s: %+v %v, quería %+v", name, got, err, c.want)
		}
	}
}

// Las reversiones se leen una vez por tronco, no por cambio; y si no se pueden leer no se da nada por llevado.
func TestChainReadsRevertsOnce(t *testing.T) {
	var out []trunks.Graft
	for tx := range uint64(50) {
		out = append(out, hop("principal", tx+10, tx+10, "v1", tx+1))
	}
	ts := []trunks.Trunk{{Name: "principal", Principal: true, GraftsOut: out}, version("v1", "principal", 5)}
	asked := map[string]int{}
	ch := trunks.NewChain(ts, func(_ context.Context, trunk string) (map[uint64][]uint64, error) {
		asked[trunk]++
		return nil, nil
	})
	for tx := range uint64(50) {
		if got, err := ch.Where(context.Background(), tx+10); err != nil || len(got) != 1 {
			t.Fatal(fmt.Sprint(got, err))
		}
	}
	if !maps.Equal(asked, map[string]int{"principal": 1, "v1": 1}) {
		t.Fatalf("lecturas de reversiones: %v", asked)
	}
	broken := errors.New("jig no contesta")
	ch = trunks.NewChain(ts, func(context.Context, string) (map[uint64][]uint64, error) { return nil, broken })
	for range 2 {
		if got, err := ch.Where(context.Background(), 10); !errors.Is(err, broken) || got != nil {
			t.Fatalf("%+v %v", got, err)
		}
	}
}

// llevar → revertir → volver a llevar → revertir: en cada paso, «dónde está», «qué le falta» y el diálogo (In) dicen lo mismo.
func TestLlevarRevertirYVolverALlevar(t *testing.T) {
	revs := map[string]map[uint64][]uint64{}
	var grafts []trunks.Graft
	rows := []store.TrunkIndex{{Tx: 6, Kind: "land"}}
	check := func(step string, want trunks.Presence) {
		t.Helper()
		// v2 sale de v1 y se lleva lo que v1 injerta; v1.1 nace de v1 en su @2, con el cambio puesto.
		ch := trunks.NewChain([]trunks.Trunk{{Name: "principal", Principal: true, GraftsOut: grafts}, version("v1", "principal", 5),
			version("v1.1", "v1", 2)}, func(_ context.Context, trunk string) (map[uint64][]uint64, error) { return revs[trunk], nil })
		got, err := ch.In(context.Background(), "v1", 6)
		if err != nil || got != want {
			t.Errorf("%s: %+v %v, quería %+v", step, got, err, want)
		}
		where, err := ch.Where(context.Background(), 6)
		if _, has := where["v1"]; err != nil || has != want.Has() {
			t.Errorf("%s: dónde está %+v %v", step, where, err)
		}
		missing, err := ch.Missing(context.Background(), "v1", rows, 5)
		if err != nil || (len(missing) == 0) != want.Has() {
			t.Errorf("%s: qué le falta %v %v", step, missing, err)
		}
		if born, err := ch.In(context.Background(), "v1.1", 6); err != nil || born.Has() != (len(grafts) > 0) {
			t.Errorf("%s: el nacido de v1@2 %+v %v", step, born, err)
		}
	}
	check("sin llevar", trunks.Presence{})
	grafts = append(grafts, hop("principal", 6, 6, "v1", 2))
	check("llevado", trunks.Presence{As: 2})
	revs["v1"] = map[uint64][]uint64{2: {3}}
	check("revertido", trunks.Presence{As: 2, Undone: true})
	grafts = append(grafts, hop("principal", 6, 6, "v1", 4))
	check("vuelto a llevar", trunks.Presence{As: 4})
	revs["v1"][4] = []uint64{5}
	check("revertido otra vez", trunks.Presence{As: 4, Undone: true})
	revs["v1"][5] = []uint64{6}
	check("revertida la reversión", trunks.Presence{As: 4})
}

// Lo que principal revierte solo sale de un tronco si se le lleva la reversión; uno nacido después ya no lo trae.
func TestReversionEnPrincipal(t *testing.T) {
	of := func(n int64) *int64 { return &n }
	revs := map[string]map[uint64][]uint64{"principal": {6: {7}}}
	read := func(_ context.Context, trunk string) (map[uint64][]uint64, error) { return revs[trunk], nil }
	ts := func(grafts ...trunks.Graft) []trunks.Trunk {
		return []trunks.Trunk{{Name: "principal", Principal: true, GraftsOut: grafts}, version("v1", "principal", 5),
			version("antes", "principal", 6), version("después", "principal", 7)}
	}
	rows := []store.TrunkIndex{{Tx: 7, Kind: "revert", OfTx: of(6)}, {Tx: 6, Kind: "land"}}
	for _, c := range []struct {
		name    string
		grafts  []trunks.Graft
		where   []string
		missing []int64
	}{
		{"solo en principal", []trunks.Graft{hop("principal", 6, 6, "v1", 2)}, []string{"antes", "v1"}, []int64{7}},
		{"llevada la reversión", []trunks.Graft{hop("principal", 6, 6, "v1", 2), hop("principal", 7, 7, "v1", 3)}, []string{"antes"}, []int64{}},
		{"sin llevar ninguno", nil, []string{"antes"}, []int64{}},
	} {
		ch := trunks.NewChain(ts(c.grafts...), read)
		where, err := ch.Where(context.Background(), 6)
		if got := slices.Sorted(maps.Keys(where)); err != nil || !slices.Equal(got, c.where) {
			t.Errorf("%s: %v %v, quería %v", c.name, got, err, c.where)
		}
		missing, err := ch.Missing(context.Background(), "v1", rows, 5)
		if err != nil || !slices.Equal(missing, c.missing) {
			t.Errorf("%s: faltan %v %v, quería %v", c.name, missing, err, c.missing)
		}
	}
	// Vuelta a poner en principal (@8): a v1, que se llevó el cambio y su reversión, le falta la vuelta; a quien no tuvo nada, el cambio.
	revs["principal"][7] = []uint64{8}
	rows = append([]store.TrunkIndex{{Tx: 8, Kind: "revert", OfTx: of(7)}}, rows...)
	for want, grafts := range map[int64][]trunks.Graft{8: {hop("principal", 6, 6, "v1", 2), hop("principal", 7, 7, "v1", 3)}, 6: nil} {
		missing, err := trunks.NewChain(ts(grafts...), read).Missing(context.Background(), "v1", rows, 5)
		if err != nil || !slices.Equal(missing, []int64{want}) {
			t.Errorf("faltan %v %v, quería @%d", missing, err, want)
		}
	}
}

func TestFromInfos(t *testing.T) {
	ts := trunks.FromInfos([]jigd.TrunkInfo{{Name: "principal"}, {Name: "v1"}, {Name: "v2"}})
	trunks.AddGrafts(ts, []trunks.Graft{hop("principal", 6, 6, "v1", 2), hop("v1", 2, 2, "v2", 3)})
	got, err := trunks.NewChain(ts, nil).Where(context.Background(), 6)
	if err != nil || got["v1"].As != 2 || got["v2"].As != 3 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestFromPrincipal(t *testing.T) {
	ts := []trunks.Trunk{{Name: "principal", Principal: true}, version("v1", "principal", 5), version("v1.1", "v1", 2), version("a", "b", 1), version("b", "a", 1)}
	for name, want := range map[string]uint64{"v1": 5, "v1.1": 5, "a": 0, "principal": 0, "nada": 0} {
		if got, ok := trunks.FromPrincipal(ts, name); got != want || ok != (want > 0) {
			t.Errorf("%s: %d %v", name, got, ok)
		}
	}
}

// En un corte solo cuenta lo que ya había pasado: ni lo llevado ni lo revertido después.
func TestEnUnCorte(t *testing.T) {
	revs := map[string]map[uint64][]uint64{"principal": {3: {7}}, "v1": {2: {3}}}
	ch := trunks.NewChain([]trunks.Trunk{{Name: "principal", Principal: true, GraftsOut: []trunks.Graft{
		hop("principal", 6, 6, "v1", 2), hop("principal", 7, 7, "v1", 4)}}, version("v1", "principal", 5)},
		func(_ context.Context, trunk string) (map[uint64][]uint64, error) { return revs[trunk], nil })
	for _, c := range []struct {
		trunk   string
		cut, tx uint64
		want    bool
	}{
		{"v1", 1, 6, false}, {"v1", 2, 6, true}, {"v1", 3, 6, false}, // llevado en @2 y revertido allí en @3
		{"v1", 3, 3, true}, {"v1", 4, 3, false}, // lo traía de nacimiento; la reversión de principal llega en @4
		{"principal", 5, 6, false}, {"principal", 6, 3, true}, {"principal", 7, 3, false},
	} {
		got, err := ch.At(context.Background(), c.trunk, c.cut, c.tx)
		if err != nil || got.Has() != c.want {
			t.Errorf("@%d en %s@%d: %+v %v, quería %v", c.tx, c.trunk, c.cut, got, err, c.want)
		}
	}
}

type logTrabado struct{ calls int }

func (l *logTrabado) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	l.calls++
	next := uint64(9)
	return jigd.LogPage{More: true, NextBefore: &next}, nil
}

// Un log que no avanza se corta a la segunda llamada como mucho y se dice.
func TestLogRevertsSinAvance(t *testing.T) {
	l := &logTrabado{}
	if _, err := trunks.LogReverts(l, "p")(context.Background(), "v1"); err == nil || !strings.Contains(err.Error(), "no avanza") || l.calls > 2 {
		t.Errorf("%d llamadas, %v", l.calls, err)
	}
}

type logRalo struct{ calls int }

func (l *logRalo) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	if l.calls++; l.calls == 1 {
		next := uint64(50_000)
		return jigd.LogPage{More: true, NextBefore: &next}, nil
	}
	of := uint64(7)
	return jigd.LogPage{LogResult: jigd.LogResult{Records: []jigd.Record{{Tx: 9, Kind: jigd.Kind{Type: "revert", Of: &of}}}}}, nil
}

// Con pocas reversiones jig devuelve páginas vacías que anuncian más: se sigue mientras el cursor avance.
func TestLogRevertsPaginaVacia(t *testing.T) {
	got, err := trunks.LogReverts(&logRalo{}, "p")(context.Background(), "v1")
	if err != nil || len(got[7]) != 1 {
		t.Errorf("%v %v", got, err)
	}
}
