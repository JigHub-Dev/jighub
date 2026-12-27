package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Revisar una propuesta por las pantallas: quién ve qué formulario, la versión que manda y lo que dice la página.

func TestRevisarPorLaWeb(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	const page = autoWebBase + "/1"
	submit := func(handle, version, verdict, body string) int {
		t.Helper()
		a.as(handle)
		return a.postForm(t, page+"/veredicto", url.Values{"version": {version}, "veredicto": {verdict}, "texto": {body}}).Code
	}
	see := func(handle string) string {
		t.Helper()
		a.as(handle)
		return a.get(t, page).Body.String()
	}

	if b := see("pia"); !strings.Contains(b, "puedes comentarla") || strings.Contains(b, `value="approve"`) || strings.Contains(b, `value="request_changes"`) {
		t.Fatal("en lo propio solo se ofrece comentar")
	}
	if b := see("diego"); !strings.Contains(b, "Tu revisión de la versión 1") || !strings.Contains(b, `value="approve"`) {
		t.Fatal("quien mantiene ve el formulario con los tres veredictos")
	}
	if code := submit("diego", "2", "approve", ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("otra versión: %d", code)
	}
	if code := submit("pia", "1", "approve", ""); code != http.StatusUnprocessableEntity {
		t.Fatalf("el propio visto bueno: %d", code)
	}
	a.as("diego")
	if w := a.postForm(t, autoWebBase+"/ajustes", url.Values{"seccion": {"unir"}, "exigir": {"si"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("ajustes: %d %s", w.Code, w.Body.String())
	}
	if b := see("eva"); !strings.Contains(b, "Falta el visto bueno") {
		t.Fatal("con el ajuste, la página dice qué falta")
	}
	if code := submit("lia", "1", "approve", ""); code != http.StatusSeeOther {
		t.Fatalf("quien solo lee opina: %d", code)
	}
	if b := see("diego"); !strings.Contains(b, "No cuenta para unir") || !strings.Contains(b, "Falta el visto bueno") {
		t.Fatal("su visto bueno se ve y no cuenta")
	}
	if code := submit("diego", "1", "request_changes", "falta un ejemplo"); code != http.StatusSeeOther {
		t.Fatalf("pedir cambios: %d", code)
	}
	b := see("eva")
	if !strings.Contains(b, "Cambios pedidos") || !strings.Contains(b, "falta un ejemplo") || !strings.Contains(b, "/1/veredicto/descartar") {
		t.Fatal("se ve el estado, el resumen y cómo descartarlo")
	}
	if b := see("pia"); strings.Contains(b, "/1/veredicto/descartar") || strings.Contains(b, "/1/veredicto/retirar") {
		t.Fatal("quien propuso no retira ni descarta lo de otros")
	}
	a.as("")
	if b := a.get(t, page).Body.String(); strings.Contains(b, `id="prop-veredicto"`) || strings.Contains(b, "No cuenta para unir") {
		t.Fatal("sin sesión no hay formulario ni el porqué")
	}
	a.as("diego")
	if list := a.get(t, autoWebBase).Body.String(); !strings.Contains(list, "Cambios pedidos") {
		t.Fatal("la lista lo marca")
	}
	if w := a.postForm(t, page+"/veredicto/retirar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("retirar: %d", w.Code)
	}
	if strings.Contains(see("diego"), "/1/veredicto/retirar") {
		t.Fatal("retirado")
	}
}

// «Unir» y «Unir cuando pase» de la web pasan por la misma regla, y el visto bueno de un agente se ve y no sirve.
func TestRevisarLaUnionPorLaWeb(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	ctx := context.Background()
	eva, err := a.q.GetUserByHandle(ctx, "eva")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := a.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "claude-eva", DisplayName: "claude-eva", ResponsibleUserID: &eva.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: a.p.OrgID, ProjectID: a.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	a.as("diego")
	if w := a.postForm(t, autoWebBase+"/ajustes", url.Values{"seccion": {"unir"}, "exigir": {"si"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("ajustes: %d %s", w.Code, w.Body.String())
	}
	if _, err := a.srv.Proposals().SubmitVerdict(ctx, a.p, bot, 1, proposals.VerdictInput{Version: 1, Verdict: proposals.VerdictApprove, Actor: authz.ActorOf(bot)}); err != nil {
		t.Fatal(err)
	}
	a.as("diego")
	if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, "Solo la revisó un agente") {
		t.Fatal("se dice que solo la revisó un agente")
	}
	if w := a.postSeen(t, autoWebBase+"/1/unir", url.Values{"version": {"1"}, "titulo": {"Una guía"}}); w.Code == http.StatusSeeOther || a.pr().State != proposals.StateOpen {
		t.Fatalf("unir sin el visto bueno de una persona: %d %s", w.Code, a.pr().State)
	}
	// «Cuando pase» sí se deja pedida sin el visto bueno (UNIR-CUANDO-PASE.md), pero en verde sigue esperando: no entra nada.
	a.mustAsk("diego")
	a.green()
	a.run()
	if pr, g := a.pr(), a.grafted(); pr.State != proposals.StateOpen || len(g) != 0 || !a.asked() {
		t.Fatalf("«cuando pase» sin el visto bueno de una persona: %s, injertos %v, pedida %v", pr.State, g, a.asked())
	}
	a.as("diego")
	if w := a.postForm(t, autoWebBase+"/1/veredicto", url.Values{"version": {"1"}, "veredicto": {"approve"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("visto bueno: %d", w.Code)
	}
	a.run()
	if pr, g := a.pr(), a.grafted(); pr.State != proposals.StateMerged || len(g) != 1 {
		t.Fatalf("con el visto bueno de una persona y en verde se une: %s, injertos %v", pr.State, g)
	}
}

func TestRevisarUnirConCambiosPedidosPideMotivoEnLaWeb(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	a.as("diego")
	if w := a.postForm(t, autoWebBase+"/1/veredicto", url.Values{"version": {"1"}, "veredicto": {"request_changes"}, "texto": {"falta un ejemplo"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("pedir cambios: %d", w.Code)
	}
	if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, "@diego pidió cambios") || !strings.Contains(b, `name="motivo"`) {
		t.Fatal("se dice antes de unir quién pidió cambios, y se pide el motivo")
	}
	// El formulario se conserva al refrescarse la página solo mientras pida lo mismo: con lo pedido retirado, se repinta.
	if b := a.get(t, autoWebBase+"/1").Body.String(); !regexp.MustCompile(`id="prop-unir" data-visto="[^"]*#diego"`).MatchString(b) {
		t.Fatal("la marca de «Unir» no dice quién pide cambios")
	}
	unir := url.Values{"version": {"1"}, "titulo": {"Una guía"}}
	if w := a.postSeen(t, autoWebBase+"/1/unir", unir); w.Code == http.StatusSeeOther || a.pr().State != proposals.StateOpen {
		t.Fatalf("sin motivo no se une: %d %s", w.Code, a.pr().State)
	}
	unir.Set("motivo", "el ejemplo entra después")
	if w := a.postSeen(t, autoWebBase+"/1/unir", unir); w.Code != http.StatusSeeOther {
		t.Fatalf("con motivo: %d %s", w.Code, w.Body.String())
	}
	if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, "la unió con cambios pedidos por @diego: el ejemplo entra después") {
		t.Fatal("el motivo queda en la conversación")
	}
}
