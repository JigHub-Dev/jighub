package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func TestAjustesDeRevisionPorAPI(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs})
	f.a.SetProposals(api.ProposalTools{Props: svc})

	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	const ruta = "/api/v1/projects/acme/abierto/proposals/settings"
	mantiene := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, o, _, _ := f.get(ruta, mantiene); code != 200 || o["review_required"] != false || o["review_dismiss_on_push"] != false {
		t.Fatalf("apagados de entrada: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"review_required":true}`); code != 200 || o["review_required"] != true || o["review_dismiss_on_push"] != false {
		t.Fatalf("encender uno: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"review_dismiss_on_push":true}`); code != 200 || o["review_required"] != true || o["review_dismiss_on_push"] != true {
		t.Fatalf("lo que no se manda se queda: %d %v", code, o)
	}
	// Sin el alcance, o sin mantener el proyecto, ni se leen ni se cambian.
	soloLee := f.token(t, f.ana, f.ana, authz.ProjectRead)
	contribuye := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	for name, tk := range map[string]string{"token sin project.settings": soloLee, "quien no mantiene": contribuye} {
		if code, o, _, _ := f.get(ruta, tk); code != 403 {
			t.Errorf("%s lee: %d %v", name, code, o)
		}
		if code, o, _ := f.send("PUT", ruta, tk, `{"review_required":false}`); code != 403 {
			t.Errorf("%s cambia: %d %v", name, code, o)
		}
	}
	if _, o, _, _ := f.get(ruta, mantiene); o["review_required"] != true {
		t.Fatalf("no cambió nada: %v", o)
	}

	// Un agente los lee y los endurece, pero no apaga ninguno.
	if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	agente := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, o, _, _ := f.get(ruta, agente); code != 200 || o["review_required"] != true {
		t.Fatalf("el agente lee: %d %v", code, o)
	}
	for _, body := range []string{`{"review_required":false}`, `{"review_dismiss_on_push":false}`} {
		if code, o, _ := f.send("PUT", ruta, agente, body); code != 403 {
			t.Errorf("el agente relaja %s: %d %v", body, code, o)
		}
	}
	if _, o, _, _ := f.get(ruta, mantiene); o["review_required"] != true || o["review_dismiss_on_push"] != true {
		t.Fatalf("el agente no cambió nada: %v", o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"review_required":false,"review_dismiss_on_push":false}`); code != 200 {
		t.Fatalf("una persona los apaga: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, agente, `{"review_required":true,"review_dismiss_on_push":true}`); code != 200 || o["review_required"] != true || o["review_dismiss_on_push"] != true {
		t.Fatalf("el agente los enciende: %d %v", code, o)
	}
	for _, body := range []string{`{"review_ask_owners":true}`} { // pedir a los responsables lo cambia solo una persona
		if code, o, _ := f.send("PUT", ruta, agente, body); code != 403 {
			t.Errorf("el agente cambia %s: %d %v", body, code, o)
		}
	}
	// Cuántos vistos buenos: de 1 a 6, un agente lo sube y no lo baja.
	if code, o, _ := f.send("PUT", ruta, agente, `{"review_min":3}`); code != 200 || o["review_min"] != float64(3) {
		t.Fatalf("el agente lo sube: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, agente, `{"review_min":2}`); code != 403 {
		t.Fatalf("el agente no lo baja: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"review_min":7}`); code != 422 {
		t.Fatalf("fuera de rango: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"review_min":2}`); code != 200 || o["review_min"] != float64(2) || o["review_required"] != true {
		t.Fatalf("una persona lo baja: %d %v", code, o)
	}
	// Conversaciones resueltas: un agente lo enciende y no lo apaga. El cierre por falta de movimiento lo lee, no lo cambia.
	if code, o, _ := f.send("PUT", ruta, agente, `{"require_resolved":true}`); code != 200 || o["require_resolved"] != true {
		t.Fatalf("el agente exige resolverlas: %d %v", code, o)
	}
	for _, body := range []string{`{"require_resolved":false}`, `{"stale_days":7}`, `{"stale_enabled":false}`, `{"stale_close_days":1}`} {
		if code, o, _ := f.send("PUT", ruta, agente, body); code != 403 {
			t.Errorf("el agente cambia %s: %d %v", body, code, o)
		}
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"require_resolved":false,"stale_days":90,"stale_close_days":30}`); code != 200 || o["require_resolved"] != false ||
		o["stale_enabled"] != true || o["stale_days"] != float64(90) || o["stale_close_days"] != float64(30) {
		t.Fatalf("una persona los cambia: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", ruta, mantiene, `{"stale_days":3}`); code != 422 {
		t.Fatalf("plazo fuera de rango: %d %v", code, o)
	}
}

// La API, MCP y `jh` no unen por al lado de la revisión, y el visto bueno de un agente no sirve. «Unir» se niega; «cuando pase» se
// deja pedida (UNIR-CUANDO-PASE.md) y en verde sigue esperando el de una persona.
func TestRevisarLaUnionPorAPIMCPyJh(t *testing.T) {
	a := newAutoAPI(t)
	if err := a.svc.SaveReviewSettings(t.Context(), a.pub, a.diego, proposals.ReviewSettings{Required: true}); err != nil {
		t.Fatal(err)
	}
	const falta = "Falta el visto bueno"
	// noEntra: con la verificación en verde y el trabajo de la cola corrido, sigue pedida y nada entró.
	noEntra := func(via string) {
		t.Helper()
		a.green()
		a.run()
		if pr, g := a.pr(a.pub), a.grafted(); pr.State != proposals.StateOpen || len(g) != 0 || !a.asked() {
			t.Fatalf("%s, sin el visto bueno de una persona: %s, %d injertos, pedida %v", via, pr.State, len(g), a.asked())
		}
	}
	if code, o, _ := a.send("POST", autoBase+"/1/merge", a.landTok, `{"version":1,"title":"Una guía"}`); code == 200 || !strings.Contains(fmt.Sprint(o), falta) {
		t.Fatalf("API unir: %d %v", code, o)
	}
	a.mustAsk()
	noEntra("API cuando pase")

	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.UserRead}
	bot, botTok := a.agenteDe(t, a.diego, "claude-diego", perms...)
	a.role(a.pub, bot, "maintainer")
	call := a.mcpReal(t, botTok)
	on := func(extra map[string]any) map[string]any {
		m := map[string]any{"project": "acme/abierto", "proposal": 1, "version": 1}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	if out, failed := call("review_proposal", on(map[string]any{"verdict": "approve"})); failed || !strings.Contains(out, "lo dio un agente") {
		t.Fatalf("MCP, visto bueno del agente: %v %s", failed, out)
	}
	if out, failed := call("merge_proposal", on(nil)); !failed || !strings.Contains(out, falta) {
		t.Fatalf("MCP merge_proposal: %v %s", failed, out)
	}
	if out, failed := call("merge_proposal", on(map[string]any{"when_green": true})); failed {
		t.Fatalf("MCP merge_proposal cuando pase: %s", out)
	}
	noEntra("MCP cuando pase")

	jh := jhDe(t, a.servidor(t), a.token(t, a.diego, a.diego, perms...))
	unir := []string{"propuesta", "unir", "acme/abierto", "1", "--version", "1"}
	if code, out := jh(unir...); code == 0 || !strings.Contains(out, falta) {
		t.Fatalf("jh %v: %d %s", unir, code, out)
	}
	if code, out := jh(append(unir[:len(unir):len(unir)], "--cuando-pase")...); code != 0 {
		t.Fatalf("jh cuando pase: %d %s", code, out)
	}
	noEntra("jh cuando pase")
	// Con el de una persona, por las mismas vías ya deja.
	if code, out := jh("propuesta", "revisar", "acme/abierto", "1", "--visto-bueno", "--version", "1"); code != 0 {
		t.Fatalf("jh visto bueno: %d %s", code, out)
	}
	if out, failed := call("merge_proposal", on(map[string]any{"when_green": true})); failed || !a.asked() {
		t.Fatalf("MCP con el visto bueno: %v %s", failed, out)
	}
	a.run()
	if pr, g := a.pr(a.pub), a.grafted(); pr.State != proposals.StateMerged || len(g) != 1 {
		t.Fatalf("con el visto bueno de una persona y en verde se une: %s, %d injertos", pr.State, len(g))
	}
}
