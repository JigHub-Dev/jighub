package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// El pedido por la API (lo que leen jh y el MCP) dice el reparo abierto y la propuesta que espera, también sin sesión en un
// proyecto público: los dos se ven ya en las revisiones y en las propuestas.
func TestPedidoDiceReparoYPropuestaEnEspera(t *testing.T) {
	f := setup(t)
	ana, _, base := pedidoAPI(t, f)
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Que se pueda exportar"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "otra-persona", Motive: "fixes #1",
		Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), "INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) VALUES ($1, $1, 1, 1, 'fixes')", f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", base+"/changes/1/reviews", ana, `{"state":"concern","body":"falta la prueba"}`); code != 201 {
		t.Fatalf("el reparo: %d %v", code, obj)
	}
	if _, err := f.q.InsertProposal(t.Context(), store.InsertProposalParams{ProjectID: f.pub.ID, Number: 2, Title: "fixes #1: la prueba que faltaba", Trunk: "principal",
		BaseTx: 1, AuthorKind: "user", AuthorID: &f.ana.ID, AuthorName: f.ana.Handle, ResponsibleID: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{ana, ""} {
		code, obj, _ := f.send("GET", base+"/requests/1", token, "")
		raw, _ := json.Marshal(obj)
		got := string(raw)
		if code != 200 || obj["status"] != "waiting_person" || !strings.Contains(got, `"open_concern":true`) || !strings.Contains(got, `"number":2`) {
			t.Fatalf("con sesión %t: %d %s", token != "", code, got)
		}
	}
}
