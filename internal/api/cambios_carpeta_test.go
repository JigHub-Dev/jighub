package api_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

func TestCambiosDeUnaCarpeta(t *testing.T) {
	f := setup(t)
	f.withTools(t)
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
}
