package api_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo que entra de un archivo lo trae quien mantiene el destino; el autor no es ninguna cuenta aunque se llame como una, nada
// menciona a nadie y quien la trae no le da el visto bueno.
func TestAPITraerPropuesta(t *testing.T) {
	// El revisor viene apagado: frena lo que el proyecto tiene escrito en jig.toml, y eso lo cuenta jig.
	f := conPropuestas(t, fakeJigd(t, func(op string, _ map[string]any) (any, string) {
		if op == "project_info" {
			return map[string]any{"scan": conReglas}, ""
		}
		return nil, "NotFound"
	}))
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/projects/acme/abierto/proposals"
	in := `{"origin":"vieja/tienda","number":7,"title":"Cupones","author":"beto","body":"Lo pidió @beto en #1","base_tx":1,"draft":false,` +
		`"patch":"diff --git a/docs/Una.md b/docs/Una.md\nnew file mode 100644\n--- /dev/null\n+++ b/docs/Una.md\n@@ -0,0 +1 @@\n+hola\n",` +
		`"comments":[{"author":"ana","body":"@beto mira esto","created_at":"2025-01-02T11:00:00Z"}]}`

	for name, tok := range map[string]string{
		"sin mantener":             f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment),
		"token sin administrar":    f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose),
		"token sin poder proponer": f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings),
	} {
		if code, o, _ := f.send("POST", base+"/import", tok, in); code != 403 {
			t.Errorf("%s: %d %v", name, code, o)
		}
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectPropose, authz.ProjectComment, authz.ProjectApprove)
	code, o, _ := f.send("POST", base+"/import", maint, in)
	if code != 201 || o["number"] != float64(1) {
		t.Fatalf("traer: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/import", maint, in); code != 200 || o["number"] != float64(1) || o["existing"] != true {
		t.Errorf("repetir: %d %v", code, o)
	}
	pr, err := f.q.GetProposal(ctx, store.GetProposalParams{ProjectID: f.pub.ID, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if pr.AuthorName != "zip:beto" || pr.AuthorID != nil {
		t.Errorf("autor: %q %v", pr.AuthorName, pr.AuthorID)
	}
	// El visto bueno de quien la trajo no vale como el de otra persona.
	if code, o, _ := f.send("POST", base+"/1/verdicts", maint, `{"version":1,"verdict":"approve"}`); code != 422 {
		t.Errorf("visto bueno de quien la trae: %d %v", code, o)
	}
	rows, err := f.pool.Query(ctx, `SELECT author_name, body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' ORDER BY created_at`, f.pub.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var who, body string
		if err := rows.Scan(&who, &body); err != nil {
			t.Fatal(err)
		}
		got = append(got, who+"|"+body)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"zip:beto|", "zip:ana|"} {
		if !slices.ContainsFunc(got, func(x string) bool { return strings.HasPrefix(x, want) }) {
			t.Errorf("falta %s en %s", want, all)
		}
	}
	if strings.Contains(all, " @beto") || strings.HasPrefix(all, "@beto") || strings.Contains(all, " #1") {
		t.Errorf("quedó una mención o una referencia viva: %s", all)
	}
	// Unida y cerrada allí quedan así, sin código nuevo en el tronco y con quién como texto.
	if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: 1, Kind: "land", Agent: "beto", Motive: "cambio", Files: 1,
		LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	merged := strings.Replace(in, `"number":7`, `"number":9,"state":"merged","merged_tx":1,"by":"ana"`, 1)
	if code, o, _ := f.send("POST", base+"/import", maint, strings.Replace(merged, `"merged_tx":1`, `"merged_tx":55`, 1)); code != 422 {
		t.Errorf("unida en un @N que no existe: %d %v", code, o)
	}
	closed := strings.Replace(in, `"number":7`, `"number":10,"state":"closed","by":"ana"`, 1)
	for state, body := range map[string]string{"merged": merged, "closed": closed} {
		code, o, _ := f.send("POST", base+"/import", maint, body)
		if code != 201 {
			t.Fatalf("%s: %d %v", state, code, o)
		}
		got, err := f.q.GetProposal(ctx, store.GetProposalParams{ProjectID: f.pub.ID, Number: int32(o["number"].(float64))})
		if err != nil || got.State != state || got.AuthorID != nil || got.MergedByID != nil {
			t.Errorf("%s: %v %+v", state, err, got)
		}
	}
	// Con una clave dentro no entra.
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	bad := strings.Replace(strings.Replace(in, `"number":7`, `"number":8`, 1), "+hola", "+"+key, 1)
	if code, o, _ := f.send("POST", base+"/import", maint, bad); code != 422 || !strings.Contains(fmt.Sprint(o), "docs/Una.md") {
		t.Errorf("con clave: %d %v", code, o)
	}
}
