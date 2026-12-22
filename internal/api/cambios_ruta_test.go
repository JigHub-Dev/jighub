package api_test

import (
	"strconv"
	"testing"

	"jighub/internal/authz"
)

// `path` pagina con el cursor de jig: llega a lo antiguo aunque una página venga vacía; con `label` se cruza aquí.
func TestFiltroPorRutaSigueElCursorDeJig(t *testing.T) {
	f := setup(t)
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "kind": map[string]any{"type": "land"}, "agent": "claude-ana", "motive": "cambio", "files": 1}
	}
	page := func(next any, txs ...int) map[string]any {
		records := []any{}
		for _, tx := range txs {
			records = append(records, rec(tx))
		}
		return map[string]any{"records": records, "more": next != nil, "next_before": next}
	}
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op != "log" || args["path"] != "viejo.go" || args["order"] != "desc" {
			return nil, "InvalidArgument"
		}
		before, _ := args["before"].(float64)
		switch {
		case args["limit"] == float64(1000) && before == 4: // con etiqueta: hasta el último etiquetado (@3)
			return page(1, 3, 1), ""
		case before > 1000: // jig agotó su presupuesto sin encontrar nada
			return page(1000), ""
		case before == 1000:
			return page(nil, 7), ""
		}
		return nil, "InvalidArgument"
	})
	f.seedTrunk(t, f.priv, 5)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	base := "/api/v1/projects/acme/cerrado"

	code, obj, arr, _ := f.get(base+"/changes?path=viejo.go", tok)
	cursor, _ := obj["next_cursor"].(string)
	if code != 200 || len(arr) != 0 || cursor == "" {
		t.Fatalf("primera página: %d %v", code, obj)
	}
	code, obj, arr, _ = f.get(base+"/changes?path=viejo.go&cursor="+cursor, tok)
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["tx"].(float64) != 7 || obj["next_cursor"] != nil {
		t.Fatalf("segunda página: %d %v", code, obj)
	}

	if code, obj, _ := f.send("POST", base+"/labels", tok, `{"name":"urgente","color":"ff0000"}`); code != 201 {
		t.Fatalf("crear etiqueta: %d %v", code, obj)
	}
	for _, tx := range []int{2, 3} {
		if code, obj, _ := f.send("PUT", base+"/changes/"+strconv.Itoa(tx)+"/labels/urgente", tok, ""); code != 204 {
			t.Fatalf("etiquetar @%d: %d %v", tx, code, obj)
		}
	}
	// jig dice que hay más por debajo de @1, pero ningún etiquetado queda ahí: no se da cursor.
	code, obj, arr, _ = f.get(base+"/changes?path=viejo.go&label=urgente", tok)
	if code != 200 || len(arr) != 1 || arr[0].(map[string]any)["tx"].(float64) != 3 || obj["next_cursor"] != nil {
		t.Fatalf("ruta con etiqueta: %d %v", code, obj)
	}
}
