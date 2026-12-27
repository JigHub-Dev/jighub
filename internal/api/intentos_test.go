package api_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Qué se intentó y no funcionó: quien no lee el proyecto no recibe nada, el filtro por archivo acota y lo señalado en otro
// tronco no se describe con los cambios de principal que llevan su mismo @N.
func TestAttempts(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i, c := range []struct {
		kind, motive string
		of           int64
	}{{"land", "cache por archivo", 0}, {"revert", "enseñaba líneas viejas", 1}, {"land", "otra cosa de principal", 0}} {
		n := int64(i + 1)
		rec := store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: n, Parent: n - 1, Kind: c.kind, Agent: "claude-ana", Motive: c.motive, Files: 1,
			LandedAt: pgtype.Timestamptz{Time: time.Now().Add(time.Duration(n)*time.Minute - time.Hour), Valid: true}}
		if c.of != 0 {
			rec.OfTx = &c.of
		}
		if err := f.q.UpsertTrunkRecord(ctx, rec); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.priv.ID, Tx: n, Touches: []byte(`[{"path":"a.go","op":"modify","size":1}]`)}); err != nil {
			t.Fatal(err)
		}
	}
	// Las rutas de código solo existen con las herramientas puestas. El verificador falso solo señala algo en el tronco v1.
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "ping" {
			return map[string]any{"capabilities": []string{}}, ""
		}
		if op != "verify_status" || args["trunk"] != "v1" {
			return map[string]any{"held": []any{}}, ""
		}
		return map[string]any{"held": []any{map[string]any{"tx": 3, "agent": "codex", "said": []string{"falla TestX"}, "time_ms": time.Now().UnixMilli()}}}, ""
	})})
	const priv = "/api/v1/projects/acme/cerrado/attempts"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)

	for name, token := range map[string]string{"sin acceso": f.token(t, f.beto, f.beto, authz.ProjectRead), "sin cuenta": ""} {
		code, obj, _ := f.send("GET", priv, token, "")
		if code != 404 || errCode(obj) != "not_found" || obj["attempts"] != nil || strings.Contains(fmt.Sprint(obj), "líneas viejas") {
			t.Errorf("%s: %d %v", name, code, obj)
		}
	}

	ask := func(query string) []map[string]any {
		t.Helper()
		code, obj, _ := f.send("GET", priv+query, ana, "")
		list, ok := obj["attempts"].([]any)
		if code != 200 || !ok {
			t.Fatalf("%q: %d %v", query, code, obj)
		}
		out := make([]map[string]any, len(list))
		for i, x := range list {
			out[i] = x.(map[string]any)
		}
		return out
	}
	refs := func(list []map[string]any) []string {
		out := []string{}
		for _, x := range list {
			out = append(out, fmt.Sprint(x["kind"], " ", x["ref"]))
		}
		return out
	}
	got := ask("")
	if !slices.Equal(refs(got), []string{"reverted @1"}) || got[0]["title"] != "cache por archivo" || got[0]["url"] != "/acme/cerrado/cambio/1" ||
		!strings.HasPrefix(fmt.Sprint(got[0]["reason"]), "Revertido en @2 ") { // en español, como el resto de la API
		t.Fatalf("lo revertido: %v", got)
	}
	if got := refs(ask("?path=otro.go&path=a.go")); !slices.Equal(got, []string{"reverted @1"}) {
		t.Errorf("por varios archivos: %v", got)
	}
	if got := refs(ask("?path=otro.go")); len(got) != 0 {
		t.Errorf("otro archivo: %v", got)
	}
	if got := refs(ask("?q=viejas")); !slices.Equal(got, []string{"reverted @1"}) {
		t.Errorf("por tema: %v", got)
	}
	if got := refs(ask("?q=memoria")); len(got) != 0 {
		t.Errorf("otro tema: %v", got)
	}
	for _, query := range []string{"?limit=41", "?path=../x"} {
		if code, obj, _ := f.send("GET", priv+query, ana, ""); code != 400 {
			t.Errorf("%s: %d %v", query, code, obj)
		}
	}

	held := ask("?trunk=v1")
	if !slices.Equal(refs(held), []string{"held v1@3", "reverted @1"}) {
		t.Fatalf("lo señalado en v1: %v", held)
	}
	if held[0]["title"] != "" || held[0]["url"] != "/acme/cerrado/cambio/3?trunk=v1" || !strings.Contains(fmt.Sprint(held[0]["reason"]), "falla TestX") {
		t.Errorf("el @3 de v1 no es el de principal: %v", held[0])
	}
}
