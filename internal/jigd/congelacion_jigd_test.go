package jigd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestFrozenDeJigSaleComoNegativaLegible(t *testing.T) {
	c := fakeJigd(t, func(op string, _ map[string]any) (any, *Error) {
		if op == "ping" {
			return map[string]any{"capabilities": []string{CapFreezeWindows}}, nil
		}
		return nil, &Error{Code: "Forbidden", Message: "el tronco principal de app está congelado (ventana 3): cierre de la entrega",
			Details: json.RawMessage(`{"reason":"frozen","trunk":"principal","freeze":3,"until_ms":1798761600000}`)}
	})
	ctx := context.Background()
	for _, k := range []struct {
		op   string
		args map[string]any
	}{
		{"land", map[string]any{"project": "app", "files": []map[string]any{{"path": "a"}}}},
		{"graft", map[string]any{"project": "app"}},
		{"revert", map[string]any{"project": "app", "tx": 2}},
		{"git_push", map[string]any{"project": "app"}},
		{"approve", map[string]any{"project": "app", "id": "A1"}},
	} {
		err := c.Call(ctx, k.op, k.args, nil)
		var shut *ClosedGate
		if !errors.As(err, &shut) {
			t.Fatalf("%s: %v", k.op, err)
		}
		for _, want := range []string{"«principal»", "1 ene 2027", "Motivo: cierre de la entrega.", "No entró nada."} {
			if !strings.Contains(shut.Motivo, want) {
				t.Errorf("%s: falta %q en %q", k.op, want, shut.Motivo)
			}
		}
		if Plain(err) != shut.Motivo {
			t.Errorf("%s: Plain = %q", k.op, Plain(err))
		}
	}
	// Lo que retira un tronco también se niega, y la frase no habla de entrar.
	for op, want := range map[string]string{"trunk_close": "El tronco sigue abierto.", "project_delete": "No se borró nada."} {
		var shut *ClosedGate
		if err := c.Call(ctx, op, map[string]any{"project": "app", "name": "v1"}, nil); !errors.As(err, &shut) || !strings.Contains(shut.Motivo, want) {
			t.Errorf("%s: %v", op, err)
		}
	}
	// Otro Forbidden no es una congelación.
	other := &Error{Op: "land", Code: "Forbidden", Message: "sin alcance", Details: json.RawMessage(`{"needed":"project:app:land"}`)}
	if got := frozenRefusal(other); got != error(other) {
		t.Errorf("se tradujo lo que no era: %v", got)
	}
}

func TestPedirLasVentanasAJig(t *testing.T) {
	var set map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{CapFreezeWindows}}, nil
		case "freeze_set":
			set = args
			return map[string]any{"project": "app", "freeze": map[string]any{"id": 7, "trunk": nil, "from_ms": 1, "until_ms": 2, "exempt": []string{}}}, nil
		case "freezes":
			return map[string]any{"project": "app", "freezes": []map[string]any{{"id": 7, "trunk": "v1", "from_ms": 1, "until_ms": 2, "exempt": []string{"ana"}, "reason": nil}}}, nil
		}
		return map[string]any{}, nil
	})
	// Ni el tronco ni el id de la petición de quien llama se cuelan en la ventana.
	ctx := WithRequestID(WithTrunk(context.Background(), "v9"), "de-otra-escritura")
	if on, err := c.FreezeWindows(ctx); err != nil || !on {
		t.Fatalf("capacidad: %v %v", on, err)
	}
	got, err := c.SetFreeze(ctx, "app", JigFreeze{FromMs: 1, UntilMs: 2, Reason: "m"})
	if err != nil || got.ID != 7 || got.Trunk != "" {
		t.Fatalf("freeze_set: %+v %v", got, err)
	}
	if _, ok := set["trunk"]; ok {
		t.Errorf("una ventana de todo el proyecto lleva tronco: %v", set)
	}
	list, err := c.Freezes(ctx, "app")
	if err != nil || len(list) != 1 || list[0].Trunk != "v1" || list[0].Exempt[0] != "ana" {
		t.Fatalf("freezes: %+v %v", list, err)
	}
}

func TestExceptSoloEnLasVentanasDeTodoElProyecto(t *testing.T) {
	var sent []map[string]any
	c := fakeJigd(t, func(op string, args map[string]any) (any, *Error) {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{CapFreezeWindows, CapFreezeExcept}}, nil
		case "freeze_set":
			sent = append(sent, args)
			return map[string]any{"project": "app", "freeze": map[string]any{"id": 1, "except": []string{"propuesta/*"}}}, nil
		}
		return map[string]any{}, nil
	})
	ctx := context.Background()
	if on, err := c.FreezeExcept(ctx); err != nil || !on {
		t.Fatalf("capacidad: %v %v", on, err)
	}
	got, err := c.SetFreeze(ctx, "app", JigFreeze{FromMs: 1, UntilMs: 2, Except: []string{"propuesta/*"}})
	if err != nil || len(got.Except) != 1 || got.Except[0] != "propuesta/*" {
		t.Fatalf("freeze_set: %+v %v", got, err)
	}
	if _, err := c.SetFreeze(ctx, "app", JigFreeze{Trunk: "v1", FromMs: 1, UntilMs: 2, Except: []string{}}); err != nil {
		t.Fatal(err)
	}
	if list, ok := sent[0]["except"].([]any); !ok || len(list) != 1 || list[0] != "propuesta/*" {
		t.Errorf("sin except: %v", sent[0])
	}
	if _, ok := sent[1]["except"]; ok {
		t.Errorf("con tronco no va except: %v", sent[1])
	}
}

func TestSinLaCapacidadNoHayVentanasEnJig(t *testing.T) {
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		return map[string]any{"capabilities": []string{}}, nil
	})
	if on, err := c.FreezeWindows(context.Background()); err != nil || on {
		t.Fatalf("un jigd anterior: %v %v", on, err)
	}
	if on, err := c.FreezeExcept(context.Background()); err != nil || on {
		t.Fatalf("un jigd anterior con except: %v %v", on, err)
	}
	if _, err := New("/no/existe.sock").FreezeWindows(context.Background()); err == nil {
		t.Fatal("sin jigd no se sabe")
	}
}
