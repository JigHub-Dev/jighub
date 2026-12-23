package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// «Hoy» cuenta lo de la persona y sus agentes en 24 horas, lo revertido, y nada de lo que no puede ver.
func TestHoyCuentaLoTuyoYSoloLoQuePuedesVer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	// Sin correo saliente la página no ofrece nada.
	expect(t, e.get(t, "/hoy"), 200, "Nada que contar", "Este servidor no envía correo")
	e.srv.SetMail(true)
	expect(t, e.get(t, "/hoy"), 200, `name="frecuencia"`)
	expect(t, e.get(t, "/ajustes/avisos"), 200, `href="/hoy#correo"`)

	landAt(t, e, p, 10, "robot", "ana", "migrar", 48*time.Hour) // fuera de la ventana, pero se revierte hoy
	landAt(t, e, p, 11, "robot", "ana", "migrar", 2*time.Hour)
	landAt(t, e, p, 12, "beto", "", "ajeno", time.Hour)
	of := int64(10)
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 13, Parent: 12, Kind: "revert", OfTx: &of, Agent: "jigd", Motive: "revierte", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/hoy"), 200, "Lo que entró: 1 cambio", "Revertido", "@10 revertido en @13", "equipo/jig")
	if strings.Contains(b, "/u/beto") {
		t.Errorf("lo de otra persona no es tuyo: %.900s", b)
	}

	// El correo está apagado: la pasada no deja nada hasta que se enciende.
	noon := time.Date(time.Now().UTC().Year(), time.Now().UTC().Month(), time.Now().UTC().Day(), 13, 0, 0, 0, time.UTC)
	if n, err := e.srv.DayDigestsForTest(ctx, noon); err != nil || n != 0 {
		t.Fatalf("apagado: %d %v", n, err)
	}
	expect(t, e.cpost(t, "/hoy/correo", url.Values{"frecuencia": {"dia"}}), 303)
	if n, err := e.srv.DayDigestsForTest(ctx, noon.Add(-6*time.Hour)); err != nil || n != 0 {
		t.Fatalf("antes de las 12 UTC: %d %v", n, err)
	}
	if n, err := e.srv.DayDigestsForTest(ctx, noon); err != nil || n != 1 {
		t.Fatalf("encendido: %d %v", n, err)
	}
	if n, err := e.srv.DayDigestsForTest(ctx, noon.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("una vez al día: %d %v", n, err)
	}
	if n, _ := e.q.CountOpenNotifications(ctx, ana.ID); n != 0 {
		t.Errorf("el resumen del día no engorda el contador: %d", n)
	}
	expect(t, e.get(t, "/para-mirar"), 200, "Hoy: ", "Ver Hoy")

	// beto no es de la organización: ni los cambios ni los avisos de un proyecto privado.
	e.sessionFor(t, beto.ID)
	b = expect(t, e.get(t, "/hoy"), 200, "Nada que contar")
	// La cabecera de todas las páginas lleva <meta name="robots">, que no es el agente.
	if sin := strings.ReplaceAll(b, `name="robots"`, ""); strings.Contains(sin, "equipo/jig") || strings.Contains(sin, "robot") {
		t.Errorf("privado para beto: %.900s", b)
	}
	_ = robot
}

// El semanal cuenta siete días, sale una vez por semana desde el lunes, no sale sin nada que contar ni con lo que la persona
// no puede ver, y se deja con el enlace del correo sin iniciar sesión.
func TestHoyCadaSemana(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	key := []byte("clave de prueba") // la de flushMail
	e.srv.SetUnsubscribe(key)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	address := "ana@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	// Hoy a las 13:00 UTC: las otras semanas se piden moviendo la fecha de siete en siete días.
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(13 * time.Hour)
	run := func(at time.Time, want int) {
		t.Helper()
		if n, err := e.srv.DayDigestsForTest(ctx, at); err != nil || n != want {
			t.Fatalf("%s: %d %v, quería %d", at, n, err, want)
		}
	}

	expect(t, e.cpost(t, "/hoy/correo", url.Values{"frecuencia": {"semana"}}), 303)
	run(now.AddDate(0, 0, -14), 0)                              // nada que contar todavía
	landAt(t, e, p, 11, "robot", "ana", "migrar", 48*time.Hour) // fuera de 24 horas, dentro de la semana
	run(now.Add(-6*time.Hour), 0)                               // antes de las 12 UTC
	run(now, 1)
	run(now.Add(time.Hour), 0) // una vez por semana
	var sent string
	for _, m := range flushMail(t, e) {
		if m.to == address && strings.Contains(m.subject, "Esta semana") {
			sent = m.body
		}
	}
	token := notify.UnsubscribeToken(key, ana.ID, notify.CatToday)
	if !strings.Contains(sent, "robot: 1 cambio") || !strings.Contains(sent, notify.UnsubscribePath+"?t="+token) {
		t.Fatalf("correo semanal: %s", sent)
	}
	anon := &env{h: e.h, q: e.q}
	expect(t, anon.get(t, notify.UnsubscribePath+"?t="+token), 200, "Dejar de recibirlo")
	if pr, err := e.q.GetPrefs(ctx, ana.ID); err != nil || !pr.DailySummary {
		t.Fatalf("el GET no da de baja: %+v %v", pr, err)
	}
	if err := notify.Unsubscribe(ctx, e.q, ana.ID, notify.CatToday); err != nil {
		t.Fatal(err)
	}
	run(now.AddDate(0, 0, -7), 0) // dado de baja: otra semana con ese cambio dentro y no sale

	// Quien no puede leer el proyecto no recibe nada de él.
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := notify.SetDayFrequency(ctx, e.q, beto.ID, notify.EveryWeek); err != nil {
		t.Fatal(err)
	}
	run(now.AddDate(0, 0, -7), 0)
}

// El semanal cuenta lo que entró en tus proyectos, también de otras personas, y las revisiones pendientes; pero solo escribe
// si hay algo posterior al envío anterior.
func TestHoySemanalSoloConNovedades(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe([]byte("clave de prueba"))
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	address := "ana@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	if _, err := notify.SetDayFrequency(ctx, e.q, ana.ID, notify.EveryWeek); err != nil {
		t.Fatal(err)
	}
	landAt(t, e, p, 11, "beto", "", "ajeno", 48*time.Hour)
	if _, err := e.q.InsertReviewRequest(ctx, store.InsertReviewRequestParams{ProjectID: p.ID, Tx: 11, RequestedName: "ana", RequestedKind: "user",
		RequestedUserID: &ana.ID, RequestedByKind: "user", RequestedByID: &beto.ID, RequestedByName: "beto"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE review_requests SET created_at = now() - interval '30 days'`)

	now := time.Now().UTC().Truncate(24 * time.Hour).Add(13 * time.Hour)
	// Cada llamada usa otra semana, que es lo que permite volver a preparar.
	run := func(weeksAgo, want int) {
		t.Helper()
		if n, err := e.srv.DayDigestsForTest(ctx, now.AddDate(0, 0, -7*weeksAgo)); err != nil || n != want {
			t.Fatalf("hace %d semanas: %d %v, quería %d", weeksAgo, n, err, want)
		}
	}
	// El envío anterior ya contó el cambio: que la revisión siga pendiente no basta.
	e.sql(t, `UPDATE notification_prefs SET summary_sent_at = now() WHERE user_id = $1`, ana.ID)
	run(0, 0)
	e.sql(t, `UPDATE notification_prefs SET summary_sent_at = now() - interval '3 days' WHERE user_id = $1`, ana.ID)
	run(1, 1)
	var sent string
	for _, m := range flushMail(t, e) {
		if m.to == address && strings.Contains(m.subject, "Esta semana") {
			sent = m.body
		}
	}
	for _, want := range []string{"equipo/jig: 1 cambio", "Espera tu revisión", "equipo/jig @11"} {
		if !strings.Contains(sent, want) {
			t.Errorf("falta %q: %s", want, sent)
		}
	}
}

// Perder el acceso a un proyecto entre preparar y enviar lo quita del correo; el resto sale. Sin nada, no sale.
func TestHoyQuitaLoQueYaNoSeLee(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe([]byte("clave de prueba"))
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	address := "eva@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: eva.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: eva.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	var projects []store.Project
	for _, slug := range []string{"secreto", "abierto"} {
		p, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &eva.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		landAt(t, e, p, 11, "otra", "", "ajeno", 48*time.Hour)
		projects = append(projects, p)
	}
	if _, err := notify.SetDayFrequency(ctx, e.q, eva.ID, notify.EveryWeek); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(24 * time.Hour).Add(13 * time.Hour)
	send := func(at time.Time, lose store.Project) (got string) {
		t.Helper()
		if n, err := e.srv.DayDigestsForTest(ctx, at); err != nil || n != 1 {
			t.Fatalf("preparar: %d %v", n, err)
		}
		e.sql(t, `DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, lose.ID, eva.ID)
		for _, m := range flushMail(t, e) {
			if m.to == address {
				got += m.body
			}
		}
		return got
	}
	if got := send(now, projects[0]); !strings.Contains(got, "equipo/abierto") || strings.Contains(got, "equipo/secreto") {
		t.Fatalf("solo lo que lee: %s", got)
	}
	e.sql(t, `UPDATE notification_prefs SET summary_sent_at = NULL WHERE user_id = $1`, eva.ID)
	if got := send(now.AddDate(0, 0, -7), projects[1]); got != "" {
		t.Fatalf("sin nada que leer no sale: %s", got)
	}
}

// Lo que un agente hizo porque nadie contestó sale en «Hoy» y en su correo hasta que alguien lo mira, y el correo sale por eso
// solo. El aviso de la web no lleva el texto del agente.
func TestHoyListaLoQueSiguioSinRespuesta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	e.srv.SetUnsubscribe([]byte("clave de prueba"))
	ana := mustUser(t, e, "ana")
	address := "ana@ejemplo.test"
	if err := e.q.SetUserEmail(ctx, store.SetUserEmailParams{ID: ana.ID, Email: &address}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO agent_questions (project_id, agent, asker, owner, question, fallback, state, expires_at, closed_at)
		SELECT p.id, 'robot', a.id, a.id, '¿qué base uso?', 'seguir con SQLite', 'expired', now() - interval '1 hour', now() - interval '1 hour'
		FROM projects p JOIN organizations o ON o.id = p.org_id, users a WHERE o.slug = 'equipo' AND p.slug = 'jig' AND a.handle = 'ana'`)
	expect(t, e.get(t, "/hoy"), 200, "Siguieron sin respuesta", "¿qué base uso?", "Siguió con: seguir con SQLite")

	expect(t, e.cpost(t, "/hoy/correo", url.Values{"frecuencia": {"dia"}}), 303)
	at := time.Now().UTC().Truncate(24 * time.Hour).Add(13 * time.Hour)
	if at.Before(time.Now()) {
		at = time.Now().UTC()
	}
	if n, err := e.srv.DayDigestsForTest(ctx, at); err != nil || n != 1 {
		t.Fatalf("correo: %d %v", n, err)
	}
	var sent string
	for _, m := range flushMail(t, e) {
		if m.to == address && strings.Contains(m.subject, "Hoy:") {
			sent = m.subject + "\n" + m.body
		}
	}
	for _, want := range []string{"siguió sin respuesta", "siguió con: seguir con SQLite"} {
		if !strings.Contains(sent, want) {
			t.Errorf("falta %q: %s", want, sent)
		}
	}
	if b := expect(t, e.get(t, "/para-mirar"), 200, "Hoy: "); strings.Contains(b, "siguió con: seguir con SQLite") {
		t.Errorf("el aviso de la web no lleva el texto: %.900s", b)
	}

	// Mirada, deja de salir.
	e.sql(t, `UPDATE agent_questions SET reviewed_at = now()`)
	expect(t, e.get(t, "/hoy"), 200, "Nada que contar")
}
