package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Aprobar y rechazar zonas por la API: solo una persona con project.approve que no sea autora ni responsable; repetir no cambia nada.
func TestAprobarZonasPorLaAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	state := map[string]string{"A1": "pending", "A2": "pending", "A3": "pending", "A4": "pending"}
	agent := map[string]string{"A1": "claude-ana", "A2": "claude-ana/pruebas", "A3": "otro-agente", "A4": "beto"} // A4: ana lo escribió y beto lo unió
	by := map[string]string{}
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		id, _ := args["id"].(string)
		if state[id] == "" {
			return nil, "NotFound"
		}
		switch op {
		case "approve", "reject":
			if state[id] == "pending" {
				state[id], by[id] = map[string]string{"approve": "landed", "reject": "rejected"}[op], args["human"].(string)
			}
			return map[string]any{"id": id, "state": state[id]}, ""
		case "approval":
			out := map[string]any{"id": id, "state": state[id], "agent": agent[id], "motive": "toca zona"}
			if id == "A4" {
				out["author"] = "ana"
			}
			if by[id] != "" {
				out["decision"] = map[string]any{"by": by[id], "human": by[id], "time": 1797865682778}
			}
			return out, ""
		}
		return nil, "InvalidArgument"
	})})
	for _, u := range []store.User{f.ana, f.beto} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/projects/acme/abierto/approvals/"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectApprove)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectApprove)
	corto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectApprove)

	check := func(token, path, body string, want int, code string) map[string]any {
		t.Helper()
		got, obj, _ := f.send("POST", base+path, token, body)
		if got != want || code != "" && errCode(obj) != code {
			t.Fatalf("%s: %d %v (quiero %d %s)", path, got, obj, want, code)
		}
		return obj
	}
	check("", "A3/approve", "", 401, "unauthorized")
	check(corto, "A3/approve", "", 403, "forbidden")
	check(bot, "A3/approve", "", 403, "forbidden")   // un agente no decide
	check(ana, "A1/approve", "", 403, "own_change")  // su propio agente
	check(ana, "A2/approve", "", 403, "own_change")  // y sus subagentes
	check(ana, "A4/approve", "", 403, "own_change")  // lo escribió ella, lo entró otra persona
	check(beto, "A4/approve", "", 403, "own_change") // y quien lo unió tampoco
	check(beto, "A9/approve", "", 404, "not_found")
	check(beto, "A3/reject", `{"reason":"  "}`, 422, "invalid")
	if o := check(beto, "A1/approve", "", 200, ""); o["decided_by"] != "beto" || o["state"] != "landed" || o["already"] != false {
		t.Fatalf("aprobar: %v", o)
	}
	if o := check(beto, "A1/approve", "", 200, ""); o["already"] != true || o["decided_by"] != "beto" {
		t.Fatalf("repetir: %v", o)
	}
	check(beto, "A1/reject", `{"reason":"tarde"}`, 409, "already_decided")
	if o := check(beto, "A3/reject", `{"reason":"falta la prueba"}`, 200, ""); o["state"] != "rejected" {
		t.Fatalf("rechazar: %v", o)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('approval.approve','approval.reject') AND actor_id = $1`, f.beto.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditoría: %d %v (quiero 2: lo repetido no se vuelve a anotar)", n, err)
	}
}
