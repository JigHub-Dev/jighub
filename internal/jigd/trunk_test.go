package jigd

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWithTrunkAddsTheArgumentToReads(t *testing.T) {
	var seen []map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		seen = append(seen, map[string]any{"op": op, "trunk": args["trunk"], "project": args["project"]})
		return map[string]any{"project": "jig", "records": []any{}, "entries": []any{}}, nil
	})
	ctx := WithTrunk(context.Background(), "v1")
	if _, err := c.Log(ctx, "jig", 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Tree(ctx, "jig", 0, ""); err != nil {
		t.Fatal(err)
	}
	// `principal` y sin tronco no llevan el parámetro; las operaciones del proyecto entero tampoco.
	if _, err := c.Log(WithTrunk(context.Background(), Principal), "jig", 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Log(context.Background(), "jig", 0, 0, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Trunks(ctx, "jig"); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 5 {
		t.Fatalf("llamadas: %v", seen)
	}
	for i, want := range []any{"v1", "v1", nil, nil, nil} {
		if seen[i]["trunk"] != want {
			t.Fatalf("llamada %d (%v): trunk = %v, quería %v", i, seen[i]["op"], seen[i]["trunk"], want)
		}
	}
}

func TestExplicitTrunkArgumentWins(t *testing.T) {
	got := withTrunkArg(WithTrunk(context.Background(), "v1"), "log", map[string]any{"project": "p", "trunk": "v2"})
	if got["trunk"] != "v2" {
		t.Fatalf("el explícito debe mandar: %v", got)
	}
	orig := map[string]any{"project": "p"}
	out := withTrunkArg(WithTrunk(context.Background(), "v1"), "log", orig)
	if _, touched := orig["trunk"]; touched || out["trunk"] != "v1" {
		t.Fatalf("no debe tocar el mapa del llamador: %v %v", orig, out)
	}
}

// La forma de cada fila que no es `principal`, como la da jig @150.
func TestTrunksDecodesRows(t *testing.T) {
	old, broken := false, false
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		if op != "trunks" || args["project"] != "jig" || args["name"] != Principal || len(args) != 2 {
			return nil, &Error{Code: "InvalidArgument", Message: "inesperado"}
		}
		row := map[string]any{"name": "propuesta/3", "state": "abierto", "purpose": "arregla X", "origin": map[string]any{"trunk": "principal", "tx": 50},
			"tip": 4, "green": nil, "incident": 7, "created_by": "ana", "created_ms": 1000, "busy_folders": 1, "last_land_ms": 2000, "keep": false,
			"grafted_to": nil, "idle_close_ms": 360000, "closes_at_ms": nil}
		if !old {
			row["pending_graft"] = map[string]any{"to": "principal", "ranges": []any{map[string]any{"from": 3, "to": 4}}, "count": 2}
			row["grafted_changes"] = []any{map[string]any{"trunk": "principal", "tx": 71, "from": 2, "to": 2, "exact": true, "squash": false}}
		}
		if broken {
			row["pending_graft"] = nil // jig: el tronco de origen falta o está roto
		}
		// Lo injertado desde `principal` no va en su fila: jig lo da arriba, con el detalle del tronco pedido.
		grafts := []any{map[string]any{"trunk": "propuesta/3", "tx": 2, "from": 66, "to": 66, "exact": true, "squash": false}}
		return map[string]any{"project": "jig", "open": 2, "max": 8, "grafted_to": grafts, "trunks": []any{
			map[string]any{"name": "principal", "state": "abierto", "tip": 70, "green": 60, "incident": nil, "keep": true, "idle_close_ms": nil, "closes_at_ms": nil},
			row,
		}}, nil
	})
	ctx := WithTrunk(context.Background(), "v9") // no debe colarse en `trunks`
	res, err := c.Trunks(ctx, "jig")
	if err != nil {
		t.Fatal(err)
	}
	if res.Open != 2 || res.Max != 8 || len(res.Trunks) != 2 || res.Trunks[0].Name != Principal {
		t.Fatalf("lista: %+v", res)
	}
	if g := res.Trunks[0].GraftedChanges; len(g) != 1 || g[0].Trunk != "propuesta/3" || g[0].Tx != 2 || g[0].From != 66 {
		t.Fatalf("injertos de principal: %+v", g)
	}
	tr := res.Trunks[1]
	if tr.Incident == nil || *tr.Incident != 7 || tr.Green != nil || tr.Origin == nil || tr.Origin.Tx != 50 || tr.CreatedBy != "ana" || tr.BusyFolders != 1 || tr.IsClosed() {
		t.Fatalf("tronco: %+v", tr)
	}
	if tr.IdleCloseMs == nil || *tr.IdleCloseMs != 360000 || tr.ClosesAtMs != nil {
		t.Fatalf("cierre con una carpeta ocupada: %+v", tr)
	}
	if tr.PendingCount() != 2 || tr.PendingGraft.To != "principal" || tr.PendingGraft.Ranges[0] != (GraftRange{From: 3, To: 4}) {
		t.Fatalf("pendiente: %+v", tr.PendingGraft)
	}
	if len(tr.GraftedChanges) != 1 || tr.GraftedChanges[0].Tx != 71 || !tr.GraftedChanges[0].Exact {
		t.Fatalf("injertos: %+v", tr.GraftedChanges)
	}

	// En `null` (el tronco de origen falta o está roto) la lista vale y esa fila dice que no se sabe.
	broken = true
	res, err = c.Trunks(ctx, "jig")
	if err != nil || len(res.Trunks) != 2 || !res.Trunks[1].PendingUnknown || res.Trunks[1].PendingGraft != nil || res.Trunks[0].PendingUnknown {
		t.Fatalf("origen roto: %v %+v", err, res.Trunks)
	}
	broken = false

	// Un jigd sin estos campos es viejo: el mensaje de versión, no ceros inventados.
	old = true
	var je *Error
	if _, err := c.Trunks(ctx, "jig"); !errors.As(err, &je) || je.Code != CodeOutdated || !strings.Contains(err.Error(), "Actualiza jigd") {
		t.Fatalf("jigd viejo: %v", err)
	}
}

func TestTrunkCreateAndCloseArguments(t *testing.T) {
	var got []map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		got = append(got, args)
		if op == "trunk_create" && args["name"] == "lleno" {
			return nil, &Error{Code: "TrunkLimit", Message: "el proyecto ya tiene 8 troncos abiertos"}
		}
		return map[string]any{}, nil
	})
	ctx := context.Background()
	if err := c.TrunkCreate(ctx, "jig", TrunkCreateInput{Name: "v1", Purpose: "mantenimiento", Origin: "principal@40", Keep: true, By: "ana"}); err != nil {
		t.Fatal(err)
	}
	if got[0]["origin"] != "principal@40" || got[0]["keep"] != true || got[0]["agent"] != "ana" || got[0]["purpose"] != "mantenimiento" {
		t.Fatalf("crear: %v", got[0])
	}
	if err := c.TrunkCreate(ctx, "jig", TrunkCreateInput{Name: "lleno", Purpose: "x"}); !IsTrunkLimit(err) {
		t.Fatalf("TrunkLimit: %v", err)
	}
	if err := c.TrunkClose(ctx, "jig", TrunkCloseInput{Name: "v1", GraftedTo: "principal", Reason: "hecho", By: "ana"}); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	if last["grafted_to"] != "principal" || last["reason"] != "hecho" || last["name"] != "v1" {
		t.Fatalf("cerrar: %v", last)
	}
}

func TestRefHelpers(t *testing.T) {
	if Ref("", 12) != "@12" || Ref(Principal, 12) != "@12" || Ref("v1", 12) != "v1@12" {
		t.Fatal("Ref")
	}
	for in, want := range map[string]struct {
		trunk string
		tx    uint64
		ok    bool
	}{
		"@12":            {Principal, 12, true},
		"v1@12":          {"v1", 12, true},
		"propuesta/3@40": {"propuesta/3", 40, true},
		"v1@verde":       {"", 0, false},
		"12":             {"", 0, false},
		"v1@0":           {"", 0, false},
		"v1@1x":          {"", 0, false},
	} {
		tr, tx, ok := ParseRef(in)
		if ok != want.ok || (ok && (tr != want.trunk || tx != want.tx)) {
			t.Errorf("ParseRef(%q) = %q, %d, %v", in, tr, tx, ok)
		}
	}
}
