package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// debajoJig: la punta es @4. @2 mete dos líneas al principio de src/a.go, @3 cambia la que era la 10 y @4 toca otra cosa.
func debajoJig(op string, args map[string]any) (any, string) {
	switch op {
	case "folders":
		return map[string]any{"project": "abierto", "tip": 4, "folders": []any{}, "trunk": map[string]any{"tip": 4}}, ""
	case "log":
		records := []any{}
		if args["trunk"] == "v1" {
			for _, tx := range []int{3, 2} {
				records = append(records, map[string]any{"tx": tx, "agent": "otro", "motive": "en v1", "kind": map[string]any{"type": "land"}, "files": 1})
			}
		}
		return map[string]any{"project": "abierto", "tip": 4, "records": records}, ""
	case "show":
		return map[string]any{"tx": args["tx"], "files": 1, "changes": []any{map[string]any{"op": "modify", "path": "src/b.go", "size": 1}}}, ""
	case "diff":
		diff := map[float64]string{2: "@@ -0,0 +1,2 @@\n+uno\n+dos\n", 3: "@@ -12,1 +12,1 @@\n-viejo\n+nuevo\n"}[args["tx"].(float64)]
		return map[string]any{"files": []any{map[string]any{"path": "src/a.go", "op": "modify", "added": 1, "removed": 1, "diff": diff}}}, ""
	}
	return nil, "InvalidArgument"
}

func seedUnder(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	f.withToolsJig(t, debajoJig)
	for _, p := range []store.Project{f.pub, f.priv} {
		f.seedTrunk(t, p, 4) // pares de «otro», impares de «claude-ana»
		for tx, path := range map[int64]string{1: "src/a.go", 2: "src/a.go", 3: "src/a.go", 4: "docs/x.md"} {
			if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx,
				Touches: []byte(`[{"path":"` + path + `","op":"modify","size":1}]`)}); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 4}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: 4}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQueCambioDebajo(t *testing.T) {
	f := setup(t)
	seedUnder(t, f)
	const base = "/api/v1/projects/acme/abierto/changed"
	ask := func(query string) map[string]any {
		t.Helper()
		code, obj, _, _ := f.get(base+query, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, obj)
		}
		return obj
	}
	// La línea 10 de @1 pasa a ser la 12 en @2 y @3 la cambia.
	got := ask("?since=@1&path=src/a.go:10")
	changes := got["changes"].([]any)
	if got["verdict"] != "same_lines" || got["next"] != float64(4) || len(changes) != 2 {
		t.Fatalf("con líneas: %v", got)
	}
	lines := func(i int) any { return changes[i].(map[string]any)["files"].([]any)[0].(map[string]any)["lines"] }
	if lines(0) != "apart" || lines(1) != "same" {
		t.Errorf("por cambio: %v %v", lines(0), lines(1))
	}
	if now := got["lines_now"].(map[string]any)["src/a.go"]; now != "12" {
		t.Errorf("dónde queda: %v", now)
	}
	for query, verdict := range map[string]string{
		"?since=1&path=src/a.go":                "same_file",
		"?since=1&path=src/":                    "same_file",
		"?since=1&path=src":                     "same_file",
		"?since=1&path=src/a.go:200":            "other_lines",
		"?since=3&path=src/":                    "clear",
		"?since=1&path=src/&except_agent=otro":  "same_file", // queda @3, de claude-ana
		"?since=2&path=docs/&except_agent=otro": "clear",
		"?since=4":                              "clear",
	} {
		if got := ask(query); got["verdict"] != verdict {
			t.Errorf("%s: %v", query, got)
		}
	}
	if got := ask("?since=0&limit=1"); got["more"] != true || got["next"] != float64(1) || got["total"] != float64(4) {
		t.Errorf("de uno en uno: %v", got)
	}
	for _, query := range []string{"", "?since=ayer", "?since=1&path=a:0", "?since=1&symbol=no%20vale", "?since=99"} {
		if code, obj, _, _ := f.get(base+query, ""); code != 400 && code != 422 {
			t.Errorf("%q: %d %v", query, code, obj)
		}
	}
	// Otro tronco: lo que tocó cada cambio se le pide a jig.
	if got := ask("?since=1&trunk=v1&path=src/"); got["verdict"] != "same_file" || got["total"] != float64(2) {
		t.Errorf("en v1: %v", got)
	}
	// Sin punta en la etiqueta: con lo mismo vigilado, 304.
	_, _, _, h := f.get(base+"?since=1&path=src/", "")
	req := httptest.NewRequest(http.MethodGet, base+"?since=1&path=src/", nil)
	req.Header.Set("If-None-Match", h.Get("ETag"))
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != http.StatusNotModified {
		t.Errorf("con ETag: %d", w.Code)
	}
}

func TestQueCambioDebajoPideLectura(t *testing.T) {
	f := setup(t)
	seedUnder(t, f)
	const private = "/api/v1/projects/acme/cerrado/changed?since=1&path=src/"
	if code, obj, _, _ := f.get(private, ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, _, _, _ := f.get(private, outsider); code != 404 {
		t.Errorf("sin acceso: %d", code)
	}
	if code, obj, _, _ := f.get(private, f.token(t, f.ana, f.ana, authz.ProjectRead)); code != 200 {
		t.Errorf("con lectura: %d %v", code, obj)
	}
	// Sin token no se aguarda.
	start := time.Now()
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto/changed?since=4&wait=20", ""); code != 200 || time.Since(start) > 10*time.Second {
		t.Errorf("anónimo con wait: %d en %s", code, time.Since(start))
	}
}

func TestPuedoEntrarSinChocar(t *testing.T) {
	f := setup(t)
	seedUnder(t, f)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/land-status?since=2&path=src/a.go:12", tok)
	if code != 200 {
		t.Fatalf("land-status: %d %v", code, obj)
	}
	under, ok := obj["underneath"].(map[string]any)
	if !ok || under["verdict"] != "same_lines" {
		t.Errorf("underneath: %v", obj)
	}
	if _, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/land-status?path=src/a.go", tok); obj["underneath"] != nil {
		t.Errorf("sin since no va: %v", obj)
	}
}
