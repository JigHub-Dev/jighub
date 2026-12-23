package trunks_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/trunks"
)

// trunkLogs da los registros pedidos de cualquier tronco.
type trunkLogs struct{}

func (trunkLogs) Log(ctx context.Context, _ string, from, to uint64, limit int) (jigd.LogResult, error) {
	var out jigd.LogResult
	for n := to; n >= from && n > 0 && len(out.Records) < limit; n-- {
		out.Records = append(out.Records, jigd.Record{Tx: n, Kind: jigd.Kind{Type: "land"}, Motive: fmt.Sprintf("%s %d", jigd.TrunkOf(ctx), n)})
	}
	return out, nil
}

func lineRefs(cs []trunks.LineChange) string {
	var out []string
	for _, c := range cs {
		s := trunks.Point{Trunk: c.Trunk, Tx: c.Tx}.Ref()
		if c.SameAs != "" {
			s += "=" + c.SameAs
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestDiverge(t *testing.T) {
	list := []trunks.Trunk{
		{Name: "principal", Principal: true, GraftsOut: []trunks.Graft{hop("principal", 7, 7, "v1", 2)}},
		version("v1", "principal", 5),
		version("v1.1", "v1", 2),
		version("v2", "principal", 8),
	}
	at := func(trunk string, tx uint64) trunks.Point { return trunks.Point{Trunk: trunk, Tx: tx} }
	for name, c := range map[string]struct {
		from, to           trunks.Point
		base               string
		onlyTo, onlyFrom   string
		toTotal, fromTotal int
	}{
		"de principal a una versión": {at("principal", 8), at("v1", 3), "principal@5",
			"v1@3 v1@2=principal@7", "principal@8 principal@7=v1@2 principal@6", 2, 3},
		"de una versión a su arreglo": {at("v1", 2), at("v1.1", 3), "v1@2", "v1.1@3 v1.1@2", "", 2, 0},
		"dos versiones": {at("v1", 2), at("v2", 2), "principal@5",
			"v2@2 principal@8 principal@7=v1@2 principal@6", "v1@2=principal@7", 4, 1},
	} {
		d, err := trunks.Diverge(context.Background(), trunkLogs{}, "p", list, c.from, c.to, 10)
		if err != nil || d == nil {
			t.Fatalf("%s: %v %v", name, d, err)
		}
		if d.Base.Ref() != c.base || lineRefs(d.OnlyTo) != c.onlyTo || lineRefs(d.OnlyFrom) != c.onlyFrom || d.OnlyToTotal != c.toTotal || d.OnlyFromTotal != c.fromTotal {
			t.Errorf("%s: %s | %s (%d) | %s (%d)", name, d.Base.Ref(), lineRefs(d.OnlyTo), d.OnlyToTotal, lineRefs(d.OnlyFrom), d.OnlyFromTotal)
		}
	}
	// El tope es por lado y el total no se recorta.
	d, err := trunks.Diverge(context.Background(), trunkLogs{}, "p", list, at("v1", 2), at("v2", 2), 2)
	if err != nil || lineRefs(d.OnlyTo) != "v2@2 principal@8" || d.OnlyToTotal != 4 {
		t.Fatalf("tope: %+v %v", d, err)
	}
	if d, err := trunks.Diverge(context.Background(), trunkLogs{}, "p", list, at("nada", 2), at("v2", 2), 2); d != nil || err != nil {
		t.Fatalf("sin línea: %+v %v", d, err)
	}
}
