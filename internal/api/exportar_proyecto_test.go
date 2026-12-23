package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/projectexport"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestExportarElProyectoEsDeLaDuenaYConElPermisoEnJh(t *testing.T) {
	f := setup(t)
	f.a.SetProjectExports(api.ProjectExportTools{Exports: func() *projectexport.Service {
		return &projectexport.Service{Q: f.q, Authz: authz.New(f.q)} // sin cola: nada de esto debe llegar a pedirla
	}})
	const base = "/api/v1/projects/acme/cerrado/exports"
	role := func(u store.User, r authz.Role) {
		t.Helper()
		if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &u.ID, Role: string(r)}); err != nil {
			t.Fatal(err)
		}
	}
	ajeno, err := f.acc.CreateAgent(context.Background(), f.caller(f.beto), accounts.AgentInput{Handle: "claude-beto"})
	if err != nil {
		t.Fatal(err)
	}
	denied := func(que string, pr tokens.Principal, code int) {
		t.Helper()
		for _, method := range []string{"GET", "POST"} {
			if got, body := sendAs(f.h, pr, method, base, ""); got != code {
				t.Errorf("%s, %s: %d %s, se esperaba %d", que, method, got, body, code)
			}
		}
	}

	denied("quien solo mantiene", jhSession(f.ana, authz.ProjectRead, authz.ProjectExport), 403)
	role(f.ana, authz.RoleOwner)
	role(f.bot, authz.RoleMaintainer)
	denied("la dueña sin el permiso", jhSession(f.ana, authz.ProjectRead, authz.ProjectLand), 403)
	denied("un agente sin el permiso", jhSession(f.bot, authz.ProjectRead, authz.ProjectLand), 403)
	denied("otra persona", jhSession(f.beto, authz.ProjectRead, authz.ProjectExport), 404)
	denied("el agente de otra persona", jhSession(ajeno, authz.ProjectRead, authz.ProjectExport), 404)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, o, _ := f.send("POST", base, bot, ""); code != 403 {
		t.Errorf("token de agente: %d %v", code, o)
	}

	if code, body := sendAs(f.h, jhSession(f.ana, authz.ProjectRead, authz.ProjectExport), "GET", base, ""); code != 200 {
		t.Fatalf("la dueña con el permiso: %d %s", code, body)
	}

	// El agente con el permiso marcado, mientras quien responde por él pueda.
	marked := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectExport)
	if code, o, _ := f.send("GET", base, marked, ""); code != 200 {
		t.Fatalf("agente con la marca: %d %v", code, o)
	}
	if err := authz.New(f.q).RecheckBacked(context.Background(), &f.bot.ID, authz.ProjectExport, authz.ProjectRes(f.priv)); err != nil {
		t.Errorf("el trabajo en segundo plano: %v", err)
	}
	role(f.ana, authz.RoleMaintainer)
	denied("el agente cuando su responsable ya no es dueña", jhSession(f.bot, authz.ProjectRead, authz.ProjectExport), 403)
	if code, o, _ := f.send("GET", base, marked, ""); code != 403 {
		t.Errorf("token marcado sin derecho del responsable: %d %v", code, o)
	}
	if err := authz.New(f.q).RecheckBacked(context.Background(), &f.bot.ID, authz.ProjectExport, authz.ProjectRes(f.priv)); err == nil {
		t.Error("el trabajo en segundo plano siguió sin derecho")
	}
}
