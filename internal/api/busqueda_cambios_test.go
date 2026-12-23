package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// GET /api/v1/search/changes solo mira y solo cuenta lo que el token puede leer.
func TestBusquedaDeCambiosAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{SearchDB: f.pool})
	seed := func(p store.Project, tx int64, agent, motive string, day int) {
		err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent,
			Motive: motive, Task: "t", Folder: "f", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: tx}); err != nil {
			t.Fatal(err)
		}
	}
	seed(f.pub, 1, "ana", "Añade la caché de autoría", 1)
	seed(f.pub, 2, "beto", "Quita la caché de autoría (WIP)", 2)
	seed(f.priv, 1, "ana", "Caché secreta zzoculta", 3)
	seed(f.priv, 2, "ana", "otra cosa zzoculta", 4) // con la ventana de 1, el privado tendría «más antiguos»

	search := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/changes?q="+url.QueryEscape(query), token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}
	if code, _, _ := search("", "cache"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, obj := search(ana, "cache")
	if code != 200 || obj["searched"].(float64) != 2 || obj["matches"].(float64) != 3 || !strings.Contains(raw, "zzoculta") {
		t.Fatalf("con acceso a los dos: %d %s", code, raw)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = search(beto, "cache")
	if code != 200 || obj["searched"].(float64) != 1 || obj["matches"].(float64) != 2 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "zzoculta") || obj["next"] != nil {
		t.Fatalf("sin acceso al privado: %d %s", code, raw)
	}
	// Por su nombre, como si no existiera.
	if code, raw, obj = search(beto, "cache proyecto:acme/cerrado"); code != 200 || obj["searched"].(float64) != 0 || strings.Contains(raw, "zzoculta") {
		t.Fatalf("proyecto: ajeno: %d %s", code, raw)
	}
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = search(only, "cache"); code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "zzoculta") {
		t.Fatalf("token de un proyecto: %d %s", code, raw)
	}
	// ruta: deja los que tocaron esa carpeta; con el índice de rutas atrasado lo dice.
	for tx, path := range map[int64]string{1: "src/a.go", 2: "docs/x.md"} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO path_touch (project_id, path, tx, op) VALUES ($1, $2, $3, 'modify')`, f.pub.ID, path, tx); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: 2}); err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = search(ana, "ruta:src proyecto:acme/abierto"); code != 200 || obj["matches"].(float64) != 1 || !strings.Contains(raw, "Añade") {
		t.Fatalf("ruta: %d %s", code, raw)
	}
	if code, raw, obj = search(ana, "ruta:sr proyecto:acme/abierto"); code != 200 || obj["matches"].(float64) != 0 {
		t.Fatalf("ruta a medias: %d %s", code, raw)
	}
	if code, raw, _ = search(ana, "cache ruta:src"); code != 200 || !strings.Contains(raw, "sus rutas todavía no se han leído") {
		t.Fatalf("sin índice de rutas: %d %s", code, raw)
	}
	if code, raw, _ = search(ana, "ruta:*.go"); code != 422 {
		t.Fatalf("comodín: %d %s", code, raw)
	}
	// Exclusiones, filtros solos y sin tildes.
	for query, want := range map[string]float64{
		"caché -wip proyecto:acme/abierto":         1,
		"cache -agente:beto proyecto:acme/abierto": 1,
		"agente:beto":                       1,
		"desde:2026-12-02 hasta:2026-12-02": 1,
		`"cache de autoria" antes:@2 org:acme proyecto:abierto`: 1,
		"cache tipo:reversión":                                  0,
		"100%":                                                  0,
	} {
		if code, raw, obj = search(ana, query); code != 200 || obj["matches"].(float64) != want {
			t.Errorf("%q: %d %s", query, code, raw)
		}
	}
	// Lo que no cabe en la ventana se dice, con desde dónde seguir.
	window := codesearch.ChangeWindow
	codesearch.ChangeWindow = 1
	defer func() { codesearch.ChangeWindow = window }()
	if code, raw, _ = search(ana, "añade proyecto:acme/abierto"); code != 200 || !strings.Contains(raw, `"older":2`) {
		t.Fatalf("ventana: %d %s", code, raw)
	}
	// Ni los «hay más» ni los «sin mirar» dicen nada de lo que no se puede leer.
	if code, raw, _ = search(beto, "cache"); code != 200 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "zzoculta") {
		t.Fatalf("ventana sin acceso al privado: %d %s", code, raw)
	}
	for _, bad := range []string{"org:acme", "antes:@2", "tipo:x"} {
		if code, _, _ = search(ana, bad); code != 422 {
			t.Errorf("%q: %d", bad, code)
		}
	}
}
