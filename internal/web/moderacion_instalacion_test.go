package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestBloqueoPorOrganizacionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	blocks := func() int {
		var n int
		_ = m.pool(t).QueryRow(ctx, `SELECT count(*) FROM org_blocks`).Scan(&n)
		return n
	}
	openDiscussion := func(title string) string {
		return m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"cuerpo de la discusión"}}).Header().Get("Location")
	}

	// La pestaña es de quien dirige la organización; un agente nunca modera, aunque tenga el rol de dueño.
	expect(t, m.owner.get(t, "/orgs/equipo/moderacion"), 200, "Bloquear a una cuenta", "Nadie está bloqueado", "Moderación")
	expect(t, m.owner.get(t, "/orgs/equipo/proyectos"), 200, "/orgs/equipo/moderacion")
	if w := m.agent.get(t, "/orgs/equipo/moderacion"); w.Code != http.StatusForbidden {
		t.Errorf("un agente no modera la organización: %d", w.Code)
	}
	if w := m.other.get(t, "/orgs/equipo/moderacion"); w.Code == http.StatusOK {
		t.Error("quien no es de la organización no ve su moderación")
	}
	form := url.Values{"cuenta": {"@beto"}, "motivo": {"Spam repetido en varios proyectos."}}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/orgs/equipo/moderacion/bloqueos", form); w.Code == http.StatusSeeOther {
			t.Errorf("%s no bloquea: %d", name, w.Code)
		}
	}
	if blocks() != 0 {
		t.Fatal("nadie sin permiso debería haber bloqueado")
	}
	// Sin motivo no hay bloqueo: la persona lo va a leer.
	expect(t, m.owner.cpost(t, "/orgs/equipo/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "motivo": {""}}), 303)
	if blocks() != 0 {
		t.Fatal("un bloqueo sin motivo no se aplica")
	}
	// Una cuenta que no existe, tampoco.
	expect(t, m.owner.cpost(t, "/orgs/equipo/moderacion/bloqueos", url.Values{"cuenta": {"nadie-asi"}, "motivo": {"x"}}), 303)
	if blocks() != 0 {
		t.Fatal("no se bloquea una cuenta inexistente")
	}

	if loc := openDiscussion("Antes del bloqueo"); !strings.Contains(loc, "/discusiones/1") {
		t.Fatalf("sin bloqueo beto abre discusiones: %s", loc)
	}
	expect(t, m.owner.cpost(t, "/orgs/equipo/moderacion/bloqueos", form), 303)
	if blocks() != 1 {
		t.Fatalf("el bloqueo debe quedar registrado: %d", blocks())
	}
	expect(t, m.owner.get(t, "/orgs/equipo/moderacion"), 200, "@beto", "Spam repetido en varios proyectos.", "bloqueada por @ana", "Quitar el bloqueo")
	// Beto recibe el aviso con el motivo en «Para mirar».
	expect(t, m.other.get(t, "/para-mirar"), 200, "Te bloquearon en los proyectos de equipo", "Motivo: Spam repetido en varios proyectos.")

	// Beto no abre discusiones ni comenta, y lee el motivo en su página.
	if loc := openDiscussion("Después del bloqueo"); strings.Contains(loc, "/discusiones/2") {
		t.Fatalf("beto no abre discusiones con el bloqueo: %s", loc)
	}
	w := m.other.cpost(t, "/equipo/jig/discusiones/1/comentarios", url.Values{"body": {"un comentario"}})
	if strings.Contains(w.Header().Get("Location"), "#c-") {
		t.Fatalf("beto no comenta con el bloqueo: %s", w.Header().Get("Location"))
	}
	b := expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "Bloqueo en la organización", "Spam repetido en varios proyectos.", "por @ana")
	if strings.Contains(b, "No tienes sanciones aquí") {
		t.Error("con un bloqueo de la organización no se dice que no hay nada")
	}
	// Quien dirige la organización sigue participando.
	if loc := m.owner.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Aviso de Ana"}, "texto": {"x"}}).Header().Get("Location"); !strings.Contains(loc, "/discusiones/2") {
		t.Errorf("ana sigue abriendo discusiones: %s", loc)
	}

	// Quitar el bloqueo: solo quien dirige.
	unblock := "/orgs/equipo/moderacion/bloqueos/" + m.beto.ID.String() + "/quitar"
	if w := m.other.cpost(t, unblock, nil); w.Code == http.StatusSeeOther {
		t.Errorf("beto no se desbloquea a sí mismo: %d", w.Code)
	}
	if blocks() != 1 {
		t.Fatal("el bloqueo sigue")
	}
	expect(t, m.owner.cpost(t, unblock, nil), 303)
	if blocks() != 0 {
		t.Fatal("el bloqueo se quitó")
	}
	if loc := openDiscussion("Ya puedo"); !strings.Contains(loc, "/discusiones/3") {
		t.Errorf("desbloqueado, beto vuelve a participar: %s", loc)
	}
	expect(t, m.other.get(t, "/equipo/jig/sancion"), 200, "No tienes sanciones aquí")

	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('moderation.org.block', 'moderation.org.unblock')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("auditoría del bloqueo y del desbloqueo: %d (%v)", n, err)
	}
}

func TestApelacionesDeLaInstalacionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	ctx := context.Background()
	admin(t, m.env, "ana")
	org, _ := m.q.GetOrgBySlug(ctx, "equipo")
	mk := func(handle string, role string) (store.User, *env) {
		u, err := m.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := m.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		s := &env{srv: m.srv, h: m.h, q: m.q, service: m.service, pl: m.pl}
		s.sessionFor(t, u.ID)
		return u, s
	}
	_, coraEnv := mk("cora", "maintainer")
	dani, daniEnv := mk("dani", "")
	state := func(user store.User) string {
		var st string
		_ = m.pool(t).QueryRow(ctx, `SELECT state FROM appeals WHERE user_id = $1`, user.ID).Scan(&st)
		return st
	}
	appealID := func(user store.User) string {
		var id string
		if err := m.pool(t).QueryRow(ctx, `SELECT id FROM appeals WHERE user_id = $1`, user.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	sanctionID := func(user store.User) string {
		var id string
		if err := m.pool(t).QueryRow(ctx, `SELECT id FROM sanctions WHERE user_id = $1`, user.ID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// Sin apelaciones: página vacía, y el enlace de la cola no cuenta nada.
	expect(t, m.owner.get(t, "/moderacion/apelaciones"), 200, "Apelaciones de la instalación", "Nadie ha apelado una sanción")
	b := expect(t, m.owner.get(t, "/moderacion"), 200, "Apelaciones", "/moderacion/apelaciones")
	if strings.Contains(b, "Apelaciones: ") {
		t.Error("sin apelaciones el enlace no cuenta nada")
	}
	// Solo quien administra la instalación entra.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent, "cora": coraEnv} {
		if w := who.get(t, "/moderacion/apelaciones"); w.Code != http.StatusForbidden {
			t.Errorf("%s no ve las apelaciones de la instalación: %d", name, w.Code)
		}
	}

	// Cora (mantenedora) sanciona a beto; beto apela; la resuelve otra persona: Ana, que administra la instalación.
	form := url.Values{"cuenta": {"beto"}, "nivel": {"bloqueo"}, "nota": {"Cuida el tono en las issues."}}
	expect(t, coraEnv.cpost(t, "/equipo/jig/moderacion/bloqueos", form), 303)
	expect(t, m.other.cpost(t, "/equipo/jig/sancion/"+sanctionID(m.beto)+"/apelar", url.Values{"texto": {"Fue un malentendido con Cora."}}), 303)
	id := appealID(m.beto)

	b = expect(t, m.owner.get(t, "/moderacion/apelaciones"), 200, "Fue un malentendido con Cora.", "Cuida el tono en las issues.", "@beto apela bloqueo", `name="decision"`, "/equipo/jig/moderacion", "1 abierta")
	if strings.Contains(b, "La puso quien mira") {
		t.Error("Ana no puso esta sanción")
	}
	expect(t, m.owner.get(t, "/moderacion"), 200, "Apelaciones: 1 abierta")

	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent, "cora": coraEnv} {
		if w := who.cpost(t, "/moderacion/apelaciones/"+id+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {"x"}}); w.Code != http.StatusForbidden {
			t.Errorf("%s no resuelve desde la instalación: %d", name, w.Code)
		}
	}
	// Sin motivo no se resuelve.
	expect(t, m.owner.cpost(t, "/moderacion/apelaciones/"+id+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {""}}), 303)
	if state(m.beto) != "abierta" {
		t.Fatalf("sin motivo no se resuelve: %s", state(m.beto))
	}
	expect(t, m.owner.cpost(t, "/moderacion/apelaciones/"+id+"/resolver", url.Values{"decision": {"aceptar"}, "nota": {"Tiene razón."}}), 303)
	if state(m.beto) != "aceptada" {
		t.Fatalf("estado = %s", state(m.beto))
	}
	if loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Ya puedo"}, "texto": {"x"}}).Header().Get("Location"); !strings.Contains(loc, "/discusiones/1") {
		t.Errorf("aceptada la apelación, beto vuelve a participar: %s", loc)
	}
	expect(t, m.owner.get(t, "/moderacion/apelaciones"), 200, "Resuelta por @ana: Tiene razón.", "Aceptada")
	if b := body(m.owner.get(t, "/moderacion")); strings.Contains(b, "Apelaciones: ") {
		t.Error("resuelta, el enlace ya no cuenta abiertas")
	}

	// Una sanción que puso Ana: mientras haya otra persona que pueda, no la resuelve ella.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"dani"}, "nivel": {"bloqueo"}, "nota": {"Ruido en las discusiones."}}), 303)
	expect(t, daniEnv.cpost(t, "/equipo/jig/sancion/"+sanctionID(dani)+"/apelar", url.Values{"texto": {"Fue un error."}}), 303)
	b = expect(t, m.owner.get(t, "/moderacion/apelaciones"), 200, "Fue un error.", "La puso quien mira")
	if strings.Contains(b, `name="decision"`) {
		t.Error("Ana no ve el formulario de resolver una apelación a su propia sanción")
	}
	did := appealID(dani)
	m.owner.cpost(t, "/moderacion/apelaciones/"+did+"/resolver", url.Values{"decision": {"rechazar"}, "nota": {"me quedo"}})
	if state(dani) != "abierta" {
		t.Fatalf("Ana no resuelve la apelación de su propia sanción: %s", state(dani))
	}

	var n int
	if err := m.pool(t).QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'moderation.appeal.resolve' AND detail->>'ambito' = 'instalacion'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("auditoría de la resolución desde la instalación: %d (%v)", n, err)
	}
}

func TestLimiteDeLaOrganizacionEnLaWeb(t *testing.T) {
	m := newModEnv(t)
	form := url.Values{"tipo": {"miembros"}, "plazo": {"24h"}, "motivo": {"oleada de spam"}}
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		if w := who.cpost(t, "/orgs/equipo/moderacion/limite", form); w.Code == http.StatusSeeOther {
			t.Errorf("%s no pone límites: %d", name, w.Code)
		}
	}
	expect(t, m.owner.cpost(t, "/orgs/equipo/moderacion/limite", form), 303)
	expect(t, m.owner.get(t, "/orgs/equipo/moderacion"), 200, "Límite de interacción", "Vigente", "oleada de spam")
	if loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Con límite"}, "texto": {"x"}}).Header().Get("Location"); strings.Contains(loc, "/discusiones/1") {
		t.Errorf("beto no abre discusiones con el límite de la organización: %s", loc)
	}
	expect(t, m.owner.cpost(t, "/orgs/equipo/moderacion/limite/quitar", url.Values{}), 303)
	if loc := m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Sin límite"}, "texto": {"x"}}).Header().Get("Location"); !strings.Contains(loc, "/discusiones/1") {
		t.Errorf("sin límite beto abre discusiones: %s", loc)
	}
	var n int
	if err := m.pool(t).QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action IN ('moderation.org.limit.set','moderation.org.limit.lift')`).Scan(&n); err != nil || n != 2 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}
