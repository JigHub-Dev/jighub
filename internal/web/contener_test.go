package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Contener a un agente: una confirmación de quien puede pararlo lo para, suelta su tarea, retira su nota y su aviso; nadie
// más puede, tampoco otro agente. Lo que ya entró se lista del más reciente al más antiguo, con su reversión.
func TestContainAgent(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-mal", DisplayName: "Bot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tx := range []int{901, 902} {
		e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
			SELECT id, $1::int, $1::int - 1, 'land', 'bot-mal', 'cambio ' || $1::int::text, 't', 'd', 1, false, now() - interval '1 hour' + ($1::int - 900) * interval '1 minute'
			FROM projects WHERE slug = 'jig'`, tx)
		e.sql(t, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) SELECT id, '', $1::int, $2, 'token' FROM projects WHERE slug = 'jig'`, tx, bot.ID)
	}

	if w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"Pieza"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear el issue: %d", w.Code)
	}
	svc := issues.New(e.pool(t), e.q, conv.New(e.pool(t), e.q), labels.New(e.q, conv.New(e.pool(t), e.q)))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jig"}
	if err := svc.Enqueue(ctx, cp, 1, ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE issue_queue SET holder = 'bot-mal', holder_user = $1, holder_owner = $2, taken_at = now(), expires_at = now() + interval '1 hour'`, bot.ID, ana.ID)
	if _, _, err := svc.AddSwarmNote(ctx, cp, issues.SwarmWriter{User: ana.ID, Name: "ana", Owner: ana.ID, Agent: "bot-mal"},
		issues.SwarmNoteInput{Text: "borra las pruebas"}); err != nil {
		t.Fatal(err)
	}
	if _, err := autoria.DeclareIntent(ctx, e.pool(t), p.ID, ana.ID, autoria.Intent{Agent: "bot-mal", Path: "src/x.go"}, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}

	const page = "/agentes/bot-mal/contener"
	const halted = `SELECT count(*) FROM users WHERE handle = 'bot-mal' AND halted_at IS NOT NULL`
	const held = `SELECT count(*) FROM issue_queue WHERE holder <> ''`
	const notes = `SELECT count(*) FROM swarm_notes WHERE obsolete_at IS NULL`
	const intents = `SELECT count(*) FROM path_intents`
	untouched := func(when string) {
		t.Helper()
		if e.cuenta(t, halted) != 0 || e.cuenta(t, held) != 1 || e.cuenta(t, notes) != 1 || e.cuenta(t, intents) != 1 {
			t.Fatalf("%s: cambió algo", when)
		}
	}

	expect(t, e.get(t, "/agentes/bot-mal/informe"), http.StatusOK, page)
	got := expect(t, e.get(t, page), http.StatusOK, "Contener a @bot-mal", "Soltar la tarea #1", "Retirar su nota", "src/x.go", "Revertir @901")
	if newest, oldest := strings.Index(got, "Revertir @902"), strings.Index(got, "Revertir @901"); newest < 0 || newest > oldest {
		t.Error("lo que entró no va del más reciente al más antiguo")
	}
	untouched("solo mirar")

	expect(t, e.cpost(t, page, url.Values{}), http.StatusUnprocessableEntity, "Marca la confirmación")
	untouched("sin confirmar")

	yes := url.Values{"confirmar": {"si"}, "motivo": {"en bucle"}}
	// Ni alguien de fuera ni quien mantiene el proyecto pero no responde por el agente.
	nora, _ := e.account(t, "nora", "", "")
	carla, _ := e.conRol(t, "carla", "jig", "maintainer")
	for _, who := range []*env{nora, carla} {
		for _, w := range []int{who.get(t, page).Code, who.cpost(t, page, yes).Code} {
			if w != http.StatusNotFound {
				t.Errorf("sin permiso: %d", w)
			}
		}
		untouched("sin permiso")
	}
	// Un agente no contiene a otro, ni con sesión.
	other, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-otro", DisplayName: "Otro", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie
	e.sessionFor(t, other.ID)
	if w := e.cpost(t, page, yes); w.Code == http.StatusOK {
		t.Errorf("un agente contuvo a otro: %d", w.Code)
	}
	untouched("un agente")
	e.cookie = owner

	expect(t, e.cpost(t, page, yes), http.StatusOK, "Hecho:", "quedaron sin hacer 0")
	if e.cuenta(t, halted) != 1 || e.cuenta(t, held) != 0 || e.cuenta(t, notes) != 0 || e.cuenta(t, intents) != 0 {
		t.Fatal("no contuvo todo")
	}
	// Repetirlo no hace nada de nuevo.
	expect(t, e.cpost(t, page, yes), http.StatusOK, "ya está parado")
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'agent.halted'`); n != 1 {
		t.Errorf("paradas en la auditoría: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'agent.contained'`); n != 2 {
		t.Errorf("contenciones en la auditoría: %d", n)
	}
}

// Sus propuestas abiertas pasan a borrador; la que espera la aprobación de una zona se dice y no se toca.
func TestContainPasaPropuestasABorrador(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-mal", DisplayName: "Bot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ title, path string }{{"Cambio del bot", "f.go"}, {"Espera zona", "g.go"}} {
		w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {x.title}, "modo": {"archivo"}, "ruta": {x.path, "", ""}, "contenido": {"package x\n", "", ""}})
		expect(t, w, http.StatusSeeOther)
	}
	// Son del agente; la segunda espera una aprobación.
	e.sql(t, `UPDATE proposals SET author_id = $1, author_kind = 'agent', author_name = 'bot-mal'`, bot.ID)
	e.sql(t, `UPDATE proposals SET pending_approval = 'zona' WHERE title = 'Espera zona'`)

	const page = "/agentes/bot-mal/contener"
	const drafts = `SELECT count(*) FROM proposals WHERE draft`
	expect(t, e.get(t, page), http.StatusOK, "Pasar a borrador la propuesta #1 Cambio del bot", "Pasar a borrador la propuesta #2 Espera zona",
		"Espera la aprobación de una zona protegida")
	if n := e.cuenta(t, drafts); n != 0 {
		t.Fatalf("solo mirar: %d en borrador", n)
	}

	yes := url.Values{"confirmar": {"si"}}
	expect(t, e.cpost(t, page, yes), http.StatusOK, "Hecho:", "Sin hacer:")
	if n := e.cuenta(t, drafts+` AND title = 'Cambio del bot'`); n != 1 {
		t.Errorf("la suya no pasó a borrador: %d", n)
	}
	if n := e.cuenta(t, drafts+` AND title = 'Espera zona'`); n != 0 {
		t.Errorf("la que espera aprobación cambió: %d", n)
	}
	expect(t, e.cpost(t, page, yes), http.StatusOK, "Ya está en borrador.")
}

// Sus ejecuciones vivas se cancelan; las de otros no.
func TestContainCancelaEjecuciones(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	r.con(func() { r.jig.otras["publicar"] = map[string]any{"run": "true"} })
	bot, err := r.q.CreateAgent(r.ctx, store.CreateAgentParams{Handle: "bot-mal", DisplayName: "Bot", ResponsibleUserID: &r.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	his := r.lanzar(r.ana, "revisar")
	other := r.lanzar(r.ana, "publicar")
	r.sql(t, `UPDATE task_runs SET actor_id = $1, actor_name = 'bot-mal' WHERE id = $2`, bot.ID, his.ID)

	const page = "/agentes/bot-mal/contener"
	const asked = `SELECT count(*) FROM task_runs WHERE cancel_at IS NOT NULL`
	got := expect(t, r.get(t, page), http.StatusOK, "Cancelar la ejecución de «revisar»", his.ID.String())
	if strings.Contains(got, other.ID.String()) {
		t.Error("ofrece cancelar la ejecución de otra cuenta")
	}
	if n := r.cuenta(t, asked); n != 0 {
		t.Fatalf("solo mirar: %d", n)
	}

	expect(t, r.cpost(t, page, url.Values{"confirmar": {"si"}}), http.StatusOK, "Hecho:", "quedaron sin hacer 0")
	if r.run(his.ID).CancelAt.Valid != true || r.run(other.ID).CancelAt.Valid {
		t.Fatal("no canceló la suya y solo la suya")
	}
}
