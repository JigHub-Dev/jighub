package api_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La base da las organizaciones por nombre y el cursor es el slug: la lista se ordena por slug antes de paginar.
func TestOrganizacionesPaginadasPorSlug(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	zzz, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzz", Name: "Aaa"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: zzz.ID, UserID: f.ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.OrgRead)
	var got []string
	cursor := ""
	for range 5 {
		code, obj, arr, _ := f.get("/api/v1/orgs?limit=1&cursor="+cursor, tok)
		if code != 200 {
			t.Fatalf("orgs: %d %v", code, obj)
		}
		got = append(got, slugs(arr, "slug")...)
		if cursor, _ = obj["next_cursor"].(string); cursor == "" {
			break
		}
	}
	if len(got) != 2 || got[0] != "acme" || got[1] != "zzz" {
		t.Fatalf("recorrido: %v", got)
	}
}

// Los filtros de `changes` se combinan y ninguno deja una página vacía con cambios más antiguos por delante.
func TestFiltrosDeCambiosCombinados(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.priv, 5) // impares de claude-ana, pares de «otro»
	if err := f.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{ProjectID: f.priv.ID, Tx: 1, Kind: "revert", Agent: "claude-ana", Motive: "deshace", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	base := "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", base+"/labels", tok, `{"name":"100%","color":"ff0000"}`); code != 201 {
		t.Fatalf("crear etiqueta: %d %v", code, obj)
	}
	for _, tx := range []int{2, 3} { // el nombre lleva «%»: la ruta lo trae escapado una sola vez
		if code, obj, _ := f.send("PUT", base+"/changes/"+strconv.Itoa(tx)+"/labels/100%25", tok, ""); code != 204 {
			t.Fatalf("etiquetar @%d: %d %v", tx, code, obj)
		}
	}
	// Un tipo que no existe se dice, no contesta una lista vacía.
	if code, obj, _ := f.send("GET", base+"/changes?kind=nada", tok, ""); code != 422 || errCode(obj) != "invalid" {
		t.Errorf("kind=nada: %d %v", code, obj)
	}
	for query, want := range map[string][]float64{
		"kind=revert&limit=1":          {1},
		"kind=revert&agent=claude-ana": {1},
		"kind=revert&agent=otro":       {},
		"label=100%25":                 {3, 2},
		"label=100%25&agent=otro":      {2},
		"label=100%25&kind=revert":     {},
	} {
		code, obj, arr, _ := f.get(base+"/changes?"+query, tok)
		if code != 200 || len(arr) != len(want) {
			t.Errorf("%s: %d %v", query, code, obj)
			continue
		}
		for i, v := range arr {
			if v.(map[string]any)["tx"].(float64) != want[i] {
				t.Errorf("%s: %v, se esperaba %v", query, arr, want)
				break
			}
		}
	}
}

// Un `state` que no vale se rechaza antes de cambiar nada, en issues y en hitos.
func TestEstadoInvalidoNoCambiaNada(t *testing.T) {
	f := setup(t)
	f.withIssues()
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	base := "/api/v1/projects/acme/abierto"
	if code, obj, _ := f.send("POST", base+"/issues", tok, `{"title":"antes"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/issues/1", tok, `{"title":"después","state":"nada"}`); code != 422 {
		t.Fatalf("state inválido: %d %v", code, obj)
	}
	if _, obj, _ := f.send("GET", base+"/issues/1", tok, ""); obj["title"] != "antes" {
		t.Errorf("el título cambió: %v", obj["title"])
	}
	code, obj, _ := f.send("POST", base+"/milestones", tok, `{"title":"v1"}`)
	if code != 201 {
		t.Fatalf("hito: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if code, obj, _ := f.send("PATCH", base+"/milestones/"+id, tok, `{"title":"v2","state":"nada"}`); code != 422 {
		t.Fatalf("state de hito inválido: %d %v", code, obj)
	}
	if _, _, arr := f.send("GET", base+"/milestones", tok, ""); len(arr) != 1 || arr[0].(map[string]any)["title"] != "v1" {
		t.Errorf("el hito cambió: %v", arr)
	}
}

// Sin token, lo que no es público responde 401 `unauthorized`, como el resto de la API.
func TestAprobacionesSinTokenUsaElCodigoComun(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	code, obj, _, h := f.get("/api/v1/projects/acme/abierto/approvals", "")
	if code != 401 || errCode(obj) != "unauthorized" || h.Get("WWW-Authenticate") == "" {
		t.Fatalf("approvals anónimo: %d %v", code, obj)
	}
}
