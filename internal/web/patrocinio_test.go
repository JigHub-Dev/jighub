package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestPatrocinioSimuladoDeUnaPersona(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana
	ana := mustUser(t, e, "ana")
	robot, _ := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	cleo, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "cleo", DisplayName: "Cleo"})
	anaCookie := e.cookie
	cookies := map[uuid.UUID]*http.Cookie{}
	as := func(u store.User) { // una sesión por persona (sessionFor crea la fila una sola vez)
		if c, ok := cookies[u.ID]; ok {
			e.cookie = c
			return
		}
		e.sessionFor(t, u.ID)
		cookies[u.ID] = e.cookie
	}

	// Sin página activa no hay botón ni página pública.
	expect(t, e.get(t, "/ajustes/patrocinio"), 200, "Patrocinio simulado", "no se paga nada", "Página activa")
	if b := body(e.get(t, "/u/ana")); strings.Contains(b, "Patrocinar") {
		t.Errorf("sin página activa no hay botón: %.300s", b)
	}
	anon := &env{h: e.h, q: e.q}
	if w := anon.get(t, "/u/ana/patrocinar"); w.Code != 404 {
		t.Errorf("una página inactiva no existe para los demás: %d", w.Code)
	}
	// Un monto mal escrito no guarda nada.
	form := url.Values{"activa": {"on"}, "titular": {"Apoya mis herramientas"}, "texto": {"Mantengo cosas pequeñas."}, "moneda": {"EUR"},
		"nivel_nombre_0": {"Café"}, "nivel_monto_0": {"cinco"}}
	expect(t, e.cpost(t, "/ajustes/patrocinio", form), 303)
	if _, err := e.q.GetSponsorProfileOfUser(ctx, &ana.ID); err == nil {
		t.Error("un monto inválido no debe guardar la página")
	}
	form.Set("nivel_monto_0", "5,00")
	form.Set("nivel_nombre_1", "Almuerzo")
	form.Set("nivel_monto_1", "20")
	form.Set("nivel_desc_1", "Una vez al mes")
	expect(t, e.cpost(t, "/ajustes/patrocinio", form), 303)
	prof, err := e.q.GetSponsorProfileOfUser(ctx, &ana.ID)
	if err != nil || !prof.Active || prof.Currency != "EUR" {
		t.Fatalf("página guardada: %+v %v", prof, err)
	}
	tiers, _ := e.q.ListSponsorTiers(ctx, prof.ID)
	if len(tiers) != 2 || tiers[0].AmountMinor != 500 || tiers[1].AmountMinor != 2000 {
		t.Fatalf("niveles: %+v", tiers)
	}

	// Botón en el perfil (muy visible que es simulado) y página pública.
	expect(t, anon.get(t, "/u/ana"), 200, "Patrocinar", "simulado")
	b := expect(t, anon.get(t, "/u/ana/patrocinar"), 200, "Patrocinar a Ana", "Apoya mis herramientas", "Patrocinio simulado", "Café", "5,00 EUR", "Almuerzo", "Entra para registrar un compromiso")
	if strings.Contains(strings.ToLower(b), "tarjeta") && !strings.Contains(b, "No te pedimos tarjeta") {
		t.Errorf("no se pide ningún dato de pago: %.400s", b)
	}
	if strings.Contains(b, `name="tarjeta"`) || strings.Contains(b, `autocomplete="cc-`) {
		t.Error("la página no debe tener campos de pago")
	}

	// El agente no recibe: su página lleva a su responsable; y no patrocina.
	w := anon.get(t, "/u/robot/patrocinar")
	if w.Code != 404 { // un agente sin perfil público no existe para quien no lo ve
		t.Errorf("un agente privado no existe: %d", w.Code)
	}
	if w := e.get(t, "/u/robot/patrocinar"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/u/ana/patrocinar" {
		t.Errorf("la página de un agente lleva a su responsable: %d %s", w.Code, w.Header().Get("Location"))
	}
	as(robot)
	expect(t, e.cpost(t, "/u/ana/patrocinar", url.Values{"nivel": {tiers[0].ID.String()}, "periodicidad": {"mensual"}, "privacidad": {"publico"}}), 303)
	if n := dbtest.PatrociniosVivos(t, e.pool(t), prof.ID); n != 0 {
		t.Fatal("un agente no patrocina")
	}
	e.cookie = anaCookie
	expect(t, e.cpost(t, "/u/ana/patrocinar", url.Values{"nivel": {tiers[0].ID.String()}, "periodicidad": {"mensual"}, "privacidad": {"publico"}}), 303)
	if n := dbtest.PatrociniosVivos(t, e.pool(t), prof.ID); n != 0 {
		t.Fatal("nadie se patrocina a sí mismo")
	}
	expect(t, e.get(t, "/u/ana/patrocinar"), 200, "Es tu propia página", "Gestionar esta página")

	// Beto se compromete (público) y Cleo, anónima.
	as(beto)
	w = e.cpost(t, "/u/ana/patrocinar", url.Values{"nivel": {tiers[1].ID.String()}, "periodicidad": {"mensual"}, "privacidad": {"publico"}, "mensaje": {"Gracias por jig"}})
	if w.Code != 303 || w.Header().Get("Location") != "/u/ana/patrocinar" {
		t.Fatalf("comprometerse: %d %s", w.Code, w.Header().Get("Location"))
	}
	live, err := e.q.GetLiveSponsorship(ctx, store.GetLiveSponsorshipParams{SponsorID: beto.ID, ProfileID: prof.ID})
	if err != nil || live.State != "simulado" || live.Provider != "prueba" || live.AmountMinor != 2000 || !strings.HasPrefix(live.ProviderRef, "simulado-") {
		t.Fatalf("compromiso: %+v %v", live, err)
	}
	expect(t, e.get(t, "/u/ana/patrocinar"), 200, "Tu compromiso", "20,00 EUR cada mes", "Cancelar mi compromiso")
	as(cleo)
	expect(t, e.cpost(t, "/u/ana/patrocinar", url.Values{"nivel": {"otro"}, "monto": {"7,5"}, "periodicidad": {"unica"}, "privacidad": {"anonimo"}}), 303)
	if l, _ := e.q.GetLiveSponsorship(ctx, store.GetLiveSponsorshipParams{SponsorID: cleo.ID, ProfileID: prof.ID}); l.AmountMinor != 750 || l.Privacy != "anonimo" {
		t.Fatalf("monto libre y anónimo: %+v", l)
	}
	// Un monto libre inválido no registra.
	expect(t, e.cpost(t, "/u/ana/patrocinar", url.Values{"nivel": {"otro"}, "monto": {"gratis"}, "periodicidad": {"unica"}, "privacidad": {"anonimo"}}), 303)

	// Lista pública: nombra a Beto, solo cuenta a Cleo.
	b = expect(t, anon.get(t, "/u/ana"), 200, "Patrocinadores", "Beto", "1 patrocinador anónimo")
	if strings.Contains(b, "Cleo") {
		t.Errorf("un anónimo no se nombra en público: %.300s", b)
	}
	// Quien gestiona ve a todos, también al anónimo.
	e.cookie = anaCookie
	expect(t, e.get(t, "/ajustes/patrocinio"), 200, "Beto", "Cleo", "anónimo", "Gracias por jig")
	// Beto ve sus compromisos y los cancela; deja de aparecer.
	as(beto)
	expect(t, e.get(t, "/ajustes/patrocinio"), 200, "Compromisos que hice", "@ana", "simulado")
	if w := e.cpost(t, "/ajustes/patrocinio/"+live.ID.String()+"/cancelar", url.Values{}); w.Code != 303 {
		t.Fatalf("cancelar: %d", w.Code)
	}
	if n := dbtest.PatrociniosVivos(t, e.pool(t), prof.ID); n != 1 {
		t.Fatalf("queda solo el de Cleo: %d", n)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, "Beto") {
		t.Errorf("tras cancelar ya no aparece: %.300s", b)
	}
	// Nadie cancela lo ajeno.
	as(cleo)
	other, _ := e.q.GetLiveSponsorship(ctx, store.GetLiveSponsorshipParams{SponsorID: cleo.ID, ProfileID: prof.ID})
	as(beto)
	e.cpost(t, "/ajustes/patrocinio/"+other.ID.String()+"/cancelar", url.Values{})
	if n := dbtest.PatrociniosVivos(t, e.pool(t), prof.ID); n != 1 {
		t.Fatal("nadie cancela el compromiso de otra persona")
	}
	if w := e.cpost(t, "/ajustes/patrocinio/"+uuid.NewString()+"/cancelar", url.Values{}); w.Code != 303 && w.Code != 404 {
		t.Errorf("cancelar algo que no existe: %d", w.Code)
	}
	// Desactivar la página la esconde otra vez.
	e.cookie = anaCookie
	form.Del("activa")
	expect(t, e.cpost(t, "/ajustes/patrocinio", form), 303)
	if w := anon.get(t, "/u/ana/patrocinar"); w.Code != 404 {
		t.Errorf("página desactivada: %d", w.Code)
	}
	if b := body(anon.get(t, "/u/ana")); strings.Contains(b, "Patrocinar") {
		t.Errorf("sin botón con la página desactivada: %.200s", b)
	}
}

func TestPatrocinioDeUnaOrganizacionYBotonEnElProyecto(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, p.ID); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	if b := body(anon.get(t, "/equipo/jig/")); strings.Contains(b, "Patrocinar") {
		t.Errorf("sin página de la organización no hay botón en la portada: %.200s", b)
	}
	expect(t, e.get(t, "/orgs/equipo/patrocinio"), 200, "Patrocinio simulado", "la página de Equipo")
	expect(t, e.cpost(t, "/orgs/equipo/patrocinio", url.Values{"activa": {"on"}, "titular": {"Equipo abierto"}, "moneda": {"USD"}, "nivel_nombre_0": {"Aliado"}, "nivel_monto_0": {"50"}}), 303)
	expect(t, anon.get(t, "/orgs/equipo/patrocinar"), 200, "Patrocinar a Equipo", "Aliado", "50,00 USD", "Patrocinio simulado")
	expect(t, anon.get(t, "/equipo/jig/"), 200, "Patrocinar", "simulado")
	expect(t, anon.get(t, "/equipo"), 200, "Patrocinar")
	// Quien no es dueña no gestiona.
	beto, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	_ = e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"})
	e.sessionFor(t, beto.ID)
	if w := e.get(t, "/orgs/equipo/patrocinio"); w.Code != 403 {
		t.Errorf("solo quien administra gestiona la página de la organización: %d", w.Code)
	}
	if w := e.cpost(t, "/orgs/equipo/patrocinio", url.Values{"activa": {"on"}, "moneda": {"USD"}}); w.Code != 403 {
		t.Errorf("tampoco guarda: %d", w.Code)
	}
	// Pero sí patrocina.
	tiers := func() []store.SponsorTier {
		pr, _ := e.q.GetSponsorProfileOfOrg(ctx, &org.ID)
		ts, _ := e.q.ListSponsorTiers(ctx, pr.ID)
		return ts
	}()
	expect(t, e.cpost(t, "/orgs/equipo/patrocinar", url.Values{"nivel": {tiers[0].ID.String()}, "periodicidad": {"anual"}, "privacidad": {"publico"}}), 303)
	expect(t, anon.get(t, "/equipo"), 200, "Beto")
}
