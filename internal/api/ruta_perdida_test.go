package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/store"
)

func TestRutaQueSeBorroDiceDondeEstaLaUltimaVersion(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{SearchDB: f.pool, JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "cat" {
			return nil, "NotFound"
		}
		return jigHandler(op, args)
	})})
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 3)
	for tx, touches := range []string{
		`[{"path":"src/a.go","op":"add","size":1}]`,
		`[{"path":"src/a.go","op":"delete","size":0}]`,
		`[{"path":"b.txt","op":"add","size":5}]`,
	} {
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: int64(tx + 1), Touches: []byte(touches)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: f.pub.ID, IndexedTip: 3}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: 3}); err != nil {
		t.Fatal(err)
	}

	code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/file?path=src/a.go", "")
	problem, _ := obj["error"].(map[string]any)
	msg, _ := problem["message"].(string)
	details, _ := problem["details"].(map[string]any)
	if code != 404 || !strings.Contains(msg, "@2 lo borró; la última versión está en @1.") || details["removed_in"] != float64(2) {
		t.Fatalf("%d %v", code, obj)
	}
}
