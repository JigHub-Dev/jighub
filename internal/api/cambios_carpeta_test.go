package api_test

import (
	"context"
	"sync/atomic"
	"testing"

	"jighub/internal/store"
)

func TestCambiosDeUnaCarpeta(t *testing.T) {
	f := setup(t)
	var borrada atomic.Bool // la carpeta deja de estar en la punta; las rutas solo se registran una vez
	f.withToolsJig(t, func(op string, args map[string]any) (any, string) {
		if op == "cat" && borrada.Load() {
			return nil, "NotFound"
		}
		return jigHandler(op, args)
	})
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 5) // pares de «otro», impares de «claude-ana»
	touched := map[int64]string{1: "src/a.go", 2: "docs/x.md", 3: "src/sub/b.go", 4: "srcfoo", 5: "docs/y.md"}
	for tx, path := range touched {
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: tx,
			Touches: []byte(`[{"path":"` + path + `","op":"add","size":1}]`)}); err != nil {
			t.Fatal(err)
		}
	}
	// El jig de juguete dice que la punta es 5 o menos: con el índice en 5 no hay nada que poner al día.
	if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: f.pub.ID, IndexedTip: 5}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: 5}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/changes"
	txs := func(q string) (got []float64) {
		code, obj, arr, _ := f.get(base+q, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", q, code, obj)
		}
		for _, v := range arr {
			got = append(got, v.(map[string]any)["tx"].(float64))
		}
		return got
	}
	// «srcfoo» no está dentro de «src/».
	if got := txs("?path=src/"); len(got) != 2 || got[0] != 3 || got[1] != 1 {
		t.Errorf("src/: %v", got)
	}
	if got := txs("?path=src/&agent=otro"); len(got) != 0 {
		t.Errorf("src/ de otro: %v", got)
	}
	if got := txs("?path=docs/&limit=1"); len(got) != 1 || got[0] != 5 {
		t.Errorf("docs/ de uno en uno: %v", got)
	}
	if got := txs("?path=nada/"); len(got) != 0 {
		t.Errorf("carpeta sin cambios: %v", got)
	}
	// Una carpeta que ya no está en la punta se reconoce por el índice, también sin «/».
	borrada.Store(true)
	if got := txs("?path=docs"); len(got) != 2 || got[0] != 5 || got[1] != 2 {
		t.Errorf("docs borrada: %v", got)
	}
}
