package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestPedirRevisionPorAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto/proposals"
	if code, o, _ := f.send("POST", base, beto, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	ruta := base + "/1/reviewers"
	cuantas := func(o map[string]any) int { l, _ := o["reviewers"].([]any); return len(l) }
	// Quien no puede unir y quien no existe: la misma negativa. Con rol de contribuidor ya se une (project.land), así que
	// quien no puede es una cuenta que solo lee.
	rita, err := f.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "rita", DisplayName: "Rita"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(t.Context(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: rita.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	for _, quien := range []string{"rita", "nadie"} {
		if code, o, _ := f.send("POST", ruta, beto, `{"user":"`+quien+`"}`); code != 422 || errCode(o) != "invalid" {
			t.Fatalf("%s: %d %v", quien, code, o)
		}
	}
	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := f.send("POST", ruta, beto, `{"user":"@ana"}`); code != 200 || cuantas(o) != 1 {
		t.Fatalf("pedir: %d %v", code, o)
	}
	solo := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, o, _ := f.send("POST", ruta, solo, `{"user":"ana"}`); code != 403 {
		t.Errorf("sin project.comment: %d %v", code, o)
	}
	if code, o, _, _ := f.get(ruta, ""); code != 200 || cuantas(o) != 0 {
		t.Errorf("un anónimo ve a quién se pidió: %d %v", code, o)
	}
	// Un agente, aunque pueda unir, no retira la que pidió otra cuenta.
	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, o, _ := f.send("DELETE", ruta+"/ana", bot, ""); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("un agente retira la de otra cuenta: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", ruta+"/ana", beto, ""); code != 200 || cuantas(o) != 0 {
		t.Fatalf("retirar: %d %v", code, o)
	}

	// Un equipo es cada una de sus personas que pueda unir.
	team, err := f.q.CreateTeam(t.Context(), store.CreateTeamParams{OrgID: f.org.ID, Slug: "nucleo", Name: "Núcleo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.AddTeamMember(t.Context(), store.AddTeamMemberParams{TeamID: team.ID, OrgID: f.org.ID, UserID: f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if code, o, _ := f.send("POST", ruta, beto, `{"user":"@acme/nucleo"}`); code != 200 || cuantas(o) != 1 {
		t.Fatalf("pedir al equipo: %d %v", code, o)
	}
	for _, quien := range []string{"acme/otro", "otra/nucleo"} {
		if code, o, _ := f.send("POST", ruta, beto, `{"user":"`+quien+`"}`); code != 422 || errCode(o) != "invalid" {
			t.Errorf("%s: %d %v", quien, code, o)
		}
	}

	// Ana pide cambios, entra otra versión y se le vuelve a pedir, una sola vez.
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, o, _ := f.send("POST", base+"/1/verdicts", ana, `{"version":1,"verdict":"request_changes","body":"falta el índice"}`); code != 201 {
		t.Fatalf("pedir cambios: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/1/versions", beto, `{"version":1,"files":[{"path":"docs/guia.md","content":"# Con índice\n"}]}`); code >= 300 {
		t.Fatalf("versión nueva: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", ruta, beto, `{"again":true,"user":"ana"}`); code != 422 {
		t.Errorf("again con user: %d %v", code, o)
	}
	deNuevo := func() int {
		code, o, _ := f.send("POST", ruta, beto, `{"again":true}`)
		if code != 200 {
			t.Fatalf("pedir otra vez: %d %v", code, o)
		}
		l, _ := o["asked_again"].([]any)
		return len(l)
	}
	if n := deNuevo(); n != 1 {
		t.Errorf("la primera vez avisa a Ana: %d", n)
	}
	if n := deNuevo(); n != 0 {
		t.Errorf("repetir no avisa: %d", n)
	}
}
