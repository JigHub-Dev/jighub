package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Los asignados de un archivo importado los enlaza quien lo subió, solo con cuentas que ya leen el proyecto y sin avisar.
func TestAPIAsignadosDeUnArchivo(t *testing.T) {
	f := conMudanza(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	cs.Member = func(context.Context, uuid.UUID, uuid.UUID) bool { return false } // decide la regla de asignar, no este atajo
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, labels.New(f.q, cs)), Conv: cs})
	if _, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "zoe", DisplayName: "Zoe"}); err != nil {
		t.Fatal(err)
	}
	eva := f.own(t, f.eva, authz.IssuesExport, authz.IssuesImport)
	id := f.uploaded(t, eva, f.zip(t, eva))
	url := destino + "/issue-imports/" + id + "/assignees"
	in := []byte(`{"assignees":[{"number":1,"handles":["ana","zoe","nadie"]},{"number":99,"handles":["ana"]}]}`)
	if w := f.do("POST", url, eva, "application/json", in); w.Code != 409 {
		t.Errorf("sin importar todavía: %d %s", w.Code, w.Body.String())
	}
	f.want(t, "POST", destino+"/issue-imports/"+id+"/confirm", eva, 200, "")
	if err := f.load.Run(ctx, uuid.MustParse(id)); err != nil {
		t.Fatal(err)
	}
	ana := f.own(t, f.ana, authz.IssuesImport)
	if w := f.do("POST", url, ana, "application/json", in); w.Code != 404 {
		t.Errorf("de otra persona: %d %s", w.Code, w.Body.String())
	}
	before := f.rows(t, `SELECT count(*) FROM notifications`)
	w := f.do("POST", url, eva, "application/json", in)
	out := object(w)
	if left, _ := out["left"].([]any); w.Code != 200 || out["assigned"] != float64(1) || len(left) != 2 || left[0] != "zoe" || left[1] != "nadie" {
		t.Fatalf("enlazar: %d %s", w.Code, w.Body.String())
	}
	if n := f.rows(t, `SELECT count(*) FROM issue_assignees a JOIN issues i ON i.id = a.issue_id WHERE i.project_id = $1 AND a.name = 'ana' AND a.user_id = $2`, f.dest.ID, f.ana.ID); n != 1 {
		t.Errorf("asignados: %d", n)
	}
	if n := f.rows(t, `SELECT count(*) FROM notifications`); n != before {
		t.Errorf("avisó: %d", n-before)
	}
}
