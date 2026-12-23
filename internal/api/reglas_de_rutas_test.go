package api_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/congelacion"
	"jighub/internal/jigd"
)

func TestReglasDeUnasRutasAntesDelLand(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"CODEOWNERS": "pagos/ @ana\n", "pagos/a.go": "package pagos\n"}}},
		Answer: func(op string, args map[string]any) (any, *jigd.Error, bool) {
			switch op {
			case "approval_policy":
				return map[string]any{"project": "cerrado", "enabled": true, "zones": []any{map[string]any{"name": "dinero"}}}, nil, true
			case "zone_for":
				held := args["path"] == "pagos/a.go"
				zones := []any{}
				if held {
					zones = append(zones, map[string]any{"zone": "dinero"})
				}
				return map[string]any{"path": args["path"], "held": held, "zones": zones}, nil, true
			}
			return nil, nil, false
		}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	freeze := congelacion.New(f.pool, authz.New(f.q))
	f.a.SetFreeze(freeze)
	f.projectRole(t, f.priv, f.bot, "contributor")
	if _, err := freeze.Create(context.Background(), f.caller(f.ana), f.priv,
		congelacion.Input{Trunk: "v1", Ends: time.Now().Add(time.Hour), Reason: "entrega"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	const base = "/api/v1/projects/acme/cerrado/land-status"

	code, obj, _ := f.send("GET", base+"?path=pagos/a.go&path=README.md", bot, "")
	if code != 200 || obj["can_land"] != true || obj["needs_approval"] != true {
		t.Fatalf("%d %v", code, obj)
	}
	paths := obj["paths"].([]any)
	first, second := paths[0].(map[string]any), paths[1].(map[string]any)
	if len(first["zones"].([]any)) != 1 || first["pattern"] != "pagos/" || len(second["zones"].([]any)) != 0 || second["owners"] != nil {
		t.Fatalf("rutas: %v", paths)
	}
	if freezes := obj["freezes"].([]any); len(freezes) != 1 || freezes[0].(map[string]any)["trunk"] != "v1" {
		t.Fatalf("congelaciones: %v", obj["freezes"])
	}
	// Preguntando por el tronco congelado, ya no se puede.
	code, obj, _ = f.send("GET", base+"?trunk=v1&path=pagos/a.go", bot, "")
	if code != 200 || obj["can_land"] != false || obj["zones_unknown"] != true {
		t.Fatalf("tronco congelado: %d %v", code, obj)
	}
	if reason := obj["reasons"].([]any)[0].(map[string]any)["reason"].(string); !strings.Contains(reason, "entrega") {
		t.Fatalf("motivo: %s", reason)
	}
	for _, bad := range []string{"?path=../x", "?path=", "?trunk=NO%20VALE", "?" + strings.Repeat("path=a&", 51)} {
		if code, obj, _ = f.send("GET", base+bad, bot, ""); code != 400 {
			t.Errorf("%s: %d %v", bad, code, obj)
		}
	}
	if code, obj, _ = f.send("GET", base+"?path=a", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Fatalf("privado ajeno: %d %v", code, obj)
	}
}
