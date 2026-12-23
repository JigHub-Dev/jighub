package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/store"
)

// Archivos borrados, peso del código y archivos de cada cambio salen del índice de rutas.
func TestBorradosPesoYArchivosPorCambio(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, jigHandler), SearchDB: f.pool})
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 3) // el @2 es de «otro»
	for tx, touches := range []string{
		`[{"path":"src/a.go","op":"add","size":1}]`,
		`[{"path":"src/a.go","op":"delete","size":0}]`,
		`[{"path":"b.txt","op":"add","size":5},{"path":"src/c.go","op":"add","size":7}]`,
	} {
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: int64(tx + 1), Touches: []byte(touches)}); err != nil {
			t.Fatal(err)
		}
	}
	// El jig de juguete dice que la punta es 3.
	if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: f.pub.ID, IndexedTip: 3}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: 3}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto"

	code, obj, _, _ := f.get(base+"/deleted-files", "")
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 1 {
		t.Fatalf("borrados: %d %v", code, obj)
	}
	if d := data[0].(map[string]any); d["path"] != "src/a.go" || d["tx"] != float64(2) || d["last_ref"] != float64(1) || d["agent"] != "otro" {
		t.Errorf("borrado: %v", d)
	}
	if _, obj, _, _ := f.get(base+"/deleted-files?path=b.txt", ""); len(obj["data"].([]any)) != 0 {
		t.Errorf("b.txt sigue ahí: %v", obj)
	}

	if _, obj, _, _ := f.get(base+"/deleted-files?q=A.GO", ""); len(obj["data"].([]any)) != 1 {
		t.Errorf("buscando a.go: %v", obj)
	}
	if _, obj, _, _ := f.get(base+"/deleted-files?q=nada", ""); len(obj["data"].([]any)) != 0 {
		t.Errorf("buscando nada: %v", obj)
	}

	code, obj, _, _ = f.get(base+"/size?limit=1", "")
	if code != 200 || obj["files"] != float64(2) || obj["bytes"] != float64(12) {
		t.Fatalf("peso: %d %v", code, obj)
	}
	if e := obj["entries"].([]any)[0].(map[string]any); e["name"] != "src" || e["kind"] != "dir" || e["bytes"] != float64(7) {
		t.Errorf("lo que más pesa: %v", e)
	}
	if l := obj["largest"].([]any); len(l) != 1 || l[0].(map[string]any)["path"] != "src/c.go" {
		t.Errorf("grandes: %v", l)
	}

	code, obj, arr, _ := f.get(base+"/changes?paths=true", "")
	if code != 200 || len(arr) != 3 {
		t.Fatalf("cambios: %d %v", code, obj)
	}
	if c := arr[0].(map[string]any); c["paths_total"] != float64(2) || c["paths"].([]any)[0].(map[string]any)["path"] != "b.txt" {
		t.Errorf("archivos del @3: %v", c)
	}

	for _, p := range []string{"/deleted-files", "/size"} {
		if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado"+p, ""); code != 404 {
			t.Errorf("anónimo en privado %s: %d", p, code)
		}
	}
}
