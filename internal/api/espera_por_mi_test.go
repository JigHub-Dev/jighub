package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
	"jighub/internal/review"
	"jighub/internal/store"
)

type waitingAnswer struct {
	ID     string         `json:"id"`
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
	JH     string         `json:"jh"`
	URL    string         `json:"url"`
}

type waitingThing struct {
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Request *struct {
		Number int    `json:"number"`
		Change int    `json:"change"`
		Title  string `json:"title"`
		URL    string `json:"url"`
	} `json:"request"`
	Stopped bool            `json:"stopped"`
	Answers []waitingAnswer `json:"answers"`
}

func (w waitingThing) answer(t *testing.T, id string) waitingAnswer {
	t.Helper()
	for _, a := range w.Answers {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("%s no tiene la respuesta %q: %+v", w.Ref, id, w.Answers)
	return waitingAnswer{}
}

func waitingFor(t *testing.T, f *fixture, path, token string) (things []waitingThing, total int, next string) {
	t.Helper()
	code, obj, _ := f.send("GET", path, token, "")
	if code != http.StatusOK {
		t.Fatalf("%s: %d %v", path, code, obj)
	}
	raw, _ := json.Marshal(obj)
	var out struct {
		Items []waitingThing `json:"items"`
		Total int            `json:"total"`
		Next  string         `json:"next_cursor"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out.Items, out.Total, out.Next
}

func refs(things []waitingThing) (out []string) {
	for _, x := range things {
		out = append(out, x.Ref)
	}
	return out
}

// «Qué espera por mí»: cada cosa una vez, con su pedido, lo parado primero; solo lo de quien pregunta; y contestar es llamar a la
// ruta que ya existía, que solo se ofrece si la credencial la alcanza.
func TestWaitingForMe(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	iss := issues.New(f.pool, f.q, cs, l)
	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: cs, Labels: l})
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	tools := api.Tools{Conv: cs, Reviews: review.New(f.q, cs), JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "show" { // el @1 lo entró un agente de otra persona
			return map[string]any{"tx": 1, "agent": "claude-beto", "kind": map[string]any{"type": "land"}}, ""
		}
		return map[string]any{}, ""
	})}
	f.a.SetTools(tools)
	f.a.SetProposals(api.ProposalTools{Props: svc})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	out, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}

	const base = "/api/v1/projects/acme/cerrado"
	all := []authz.Action{authz.UserRead, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand}
	ana := f.token(t, f.ana, f.ana, all...)
	beto := f.token(t, f.beto, f.beto, all...)
	exec(`INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, 1, 0, 'land', 'claude-beto', 'arregla', 'login', 'c-01', 1, false, now() - interval '30 days')`, f.priv.ID)
	// El pedido #1 tiene la parte #2; el #3 va suelto y agotó sus intentos.
	for _, title := range []string{"Pedido grande", "Una parte", "Suelto"} {
		if code, o, _ := f.send("POST", base+"/issues", ana, fmt.Sprintf(`{"title":%q}`, title)); code != 201 {
			t.Fatalf("issue: %d %v", code, o)
		}
	}
	exec(`INSERT INTO issue_parents (child_id, parent_id, created_by)
		SELECT c.id, p.id, 'ana' FROM issues c JOIN issues p ON p.project_id = c.project_id AND p.number = 1 WHERE c.project_id = $1 AND c.number = 2`, f.priv.ID)
	exec(`INSERT INTO issue_queue (issue_id, project_id, tries, added_at) SELECT id, project_id, $2, now() - interval '3 days' FROM issues WHERE project_id = $1 AND number = 3`,
		f.priv.ID, issues.QueueMaxTries)
	// beto propone la parte y le pide a ana que la revise: es a la vez «pedida» y «puedes unir».
	if code, o, _ := f.send("POST", base+"/proposals", beto, `{"title":"La parte","body":"cierra #2","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	// La propuesta comparte numeración con los issues: es la #4.
	if code, o, _ := f.send("POST", base+"/proposals/4/reviewers", beto, `{"user":"ana"}`); code >= 300 {
		t.Fatalf("pedir revisión: %d %v", code, o)
	}
	// Una pregunta que tiene parado a un agente de ana, sobre la parte, y una revisión de un @N ya entrado, que no para nada.
	exec(`INSERT INTO agent_questions (project_id, agent, asker, owner, question, options, issue_id, blocked, created_at, expires_at)
		SELECT $1, 'claude-ana', $2, $3, '¿Postgres o SQLite?', '{Postgres,SQLite}', id, true, now() - interval '1 day', $4 FROM issues WHERE project_id = $1 AND number = 2`,
		f.priv.ID, f.bot.ID, f.ana.ID, time.Now().Add(24*time.Hour))
	exec(`INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_id, requested_by_name, note, created_at)
		VALUES ($1, 1, 'ana', 'user', $2, 'user', $3, 'beto', '', now() - interval '30 days')`, f.priv.ID, f.ana.ID, f.beto.ID)

	waitingJoinsReads(t, f, tools, ana, beto, f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead))

	things, total, _ := waitingFor(t, f, "/api/v1/user/waiting", ana)
	// Lo parado primero y por antigüedad; la propuesta, una sola vez; el @N, que es lo más viejo, al final porque no para a nadie.
	want := []string{"cola:acme/cerrado:cola 3", "pregunta:acme/cerrado:", "propuesta:acme/cerrado:4", "cambio:acme/cerrado:1"}
	got := refs(things)
	if total != 4 || len(got) != 4 || got[0] != want[0] || got[2] != want[2] || got[3] != want[3] || things[1].Kind != "pregunta" {
		t.Fatalf("filas: %d %v", total, got)
	}
	tries, question, proposal, change := things[0], things[1], things[2], things[3]
	if !tries.Stopped || !question.Stopped || !proposal.Stopped || change.Stopped || proposal.Kind != "pedida" {
		t.Fatalf("parados: %+v", things)
	}
	if tries.Request != nil {
		t.Fatalf("un issue suelto no es un pedido: %+v", tries.Request)
	}
	for _, x := range []waitingThing{question, proposal} {
		if x.Request == nil || x.Request.Number != 1 || x.Request.Title != "Pedido grande" {
			t.Fatalf("%s sin su pedido: %+v", x.Ref, x.Request)
		}
	}
	// El @N no es de ningún issue: su pedido es el automático de quien lo entró.
	if x := change.Request; x == nil || x.Change != 1 || x.Number != 0 || x.Title != "login" || !strings.HasSuffix(x.URL, "/acme/cerrado/cambio/1") {
		t.Fatalf("el @1 sin su pedido automático: %+v", change.Request)
	}
	// Contestar una pregunta es de una persona en la web: no hay ruta que ofrecer.
	for _, a := range question.Answers {
		if a.Method != "" || a.Path != "" {
			t.Fatalf("la pregunta ofrece una ruta: %+v", a)
		}
	}

	// Sin permiso de entrar cambios, la cola y el @N se ven con su enlace y sin ruta.
	short, _, _ := waitingFor(t, f, "/api/v1/user/waiting", f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead))
	for _, x := range short {
		for _, a := range x.Answers {
			if a.Method != "" || a.JH != "" {
				t.Fatalf("una ficha de solo lectura recibe cómo escribir: %s %+v", x.Ref, a)
			}
		}
		if x.answer(t, "abrir").URL == "" {
			t.Fatalf("sin enlace: %s", x.Ref)
		}
	}
	// Nada del proyecto privado a quien no lo lee, ni a un agente lo que es de personas.
	for name, token := range map[string]string{
		"sin acceso": f.token(t, out, out, authz.UserRead, authz.ProjectRead),
		"un agente":  f.token(t, f.bot, f.ana, authz.UserRead, authz.ProjectRead),
	} {
		if things, total, _ := waitingFor(t, f, "/api/v1/user/waiting", token); total != 0 || len(things) != 0 {
			t.Errorf("%s ve %v", name, refs(things))
		}
	}
	if code, _, _ := f.send("GET", "/api/v1/user/waiting", "", ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d", code)
	}

	// Por páginas sale lo mismo, sin repetir ni saltarse nada.
	var paged []string
	path := "/api/v1/user/waiting?limit=3"
	for pages := 0; path != "" && pages < 5; pages++ {
		page, _, next := waitingFor(t, f, path, ana)
		paged, path = append(paged, refs(page)...), ""
		if next != "" {
			path = "/api/v1/user/waiting?limit=3&cursor=" + next
		}
	}
	if !slices.Equal(paged, got) {
		t.Fatalf("por páginas: %v", paged)
	}

	// Contestar con lo que trae la lista.
	for _, x := range []struct {
		thing waitingThing
		id    string
	}{{tries, "devolver"}, {proposal, "aprobar"}, {change, "ok"}} {
		a := x.thing.answer(t, x.id)
		body, _ := json.Marshal(a.Body)
		if a.Method == "" || a.Path == "" {
			t.Fatalf("%s sin ruta: %+v", x.thing.Ref, a)
		}
		if code, o, _ := f.send(a.Method, a.Path, ana, string(body)); code >= 300 {
			t.Fatalf("%s con %s: %d %v", x.thing.Ref, a.Path, code, o)
		}
	}
	// La propuesta y el @N ya no salen. El issue devuelto sigue en la cola desde hace días sin que nadie lo tome: pasa a pedir eso.
	left, _, _ := waitingFor(t, f, "/api/v1/user/waiting", ana)
	if got := refs(left); len(got) != 2 || got[0] != "cola:acme/cerrado:sin agente 3" || left[1].Kind != "pregunta" {
		t.Fatalf("después de contestar: %v", got)
	}
}

// Las colas: el ofrecimiento, la sugerencia a la wiki y los issues pasados de tope o sin agente se contestan con las rutas que ya
// había. Solo las ve quien mantiene, y aceptar o mandar en la cola sigue siendo de una persona.
func TestWaitingForMeQueues(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool, Com: community.New(f.pool, f.q)})
	f.withWiki()
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, cs, nil)}) // con esto se registra la ruta
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const base = "/api/v1/projects/acme/cerrado"
	all := []authz.Action{authz.UserRead, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings}
	ana := f.token(t, f.ana, f.ana, all...)
	agent := f.token(t, f.bot, f.ana, all...)
	for _, title := range []string{"Con tope", "Sin quien lo tome"} {
		if code, o, _ := f.send("POST", base+"/issues", ana, fmt.Sprintf(`{"title":%q}`, title)); code != 201 {
			t.Fatalf("issue: %d %v", code, o)
		}
	}
	// El agente es del proyecto: lo que se le niegue no es por no verlo.
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO issue_queue (issue_id, project_id, added_at)
		SELECT id, project_id, now() - CASE number WHEN 2 THEN interval '3 days' ELSE interval '0' END FROM issues WHERE project_id = $1`, f.priv.ID)
	exec(`INSERT INTO issue_queue_caps (issue_id, project_id, max_minutes, spent_seconds) SELECT id, project_id, 1, 600 FROM issues WHERE project_id = $1 AND number = 1`, f.priv.ID)
	exec(`INSERT INTO help_offers (org_id, project_id, user_id, root_id, body, created_at) VALUES ($1, $2, $3, $3, 'Puedo ayudar', now() - interval '1 hour')`,
		f.org.ID, f.priv.ID, f.beto.ID)
	exec(`INSERT INTO wiki_suggestions (project_id, number, title, body, owner_id, author_kind, author_name, created_at)
		VALUES ($1, 1, 'Manual', 'x', $2, 'user', 'beto', now() - interval '1 hour')`, f.priv.ID, f.beto.ID)

	list := func(token string) map[string]waitingThing {
		t.Helper()
		things, total, _ := waitingFor(t, f, "/api/v1/user/waiting", token)
		out := map[string]waitingThing{}
		for _, x := range things {
			out[x.Kind] = x
		}
		if total != len(things) || len(out) != len(things) {
			t.Fatalf("repetidas: %v", refs(things))
		}
		return out
	}
	things := list(ana)
	if len(things) != 4 {
		t.Fatalf("filas: %v", things)
	}
	offer, suggestion, capped, unmatched := things["ofrecimiento"], things["sugerencia"], things["pasado"], things["sin_agente"]
	if !strings.HasPrefix(offer.Ref, "ofrecimiento:acme/cerrado:ofrecimiento ") || len(offer.Ref) < 60 {
		t.Fatalf("la oferta no se identifica por lo que es: %q", offer.Ref)
	}
	// Quien contribuye manda en la cola, pero no contesta por el proyecto.
	if got := list(f.token(t, f.beto, f.beto, all...)); len(got) != 2 || got["pasado"].Ref == "" || got["sin_agente"].Ref == "" {
		t.Errorf("quien contribuye ve %v", got)
	}
	for name, token := range map[string]string{
		"un agente":    agent,
		"solo lectura": f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead),
	} {
		if got := list(token); len(got) != 0 {
			t.Errorf("%s ve %v", name, got)
		}
	}

	do := func(token string, x waitingThing, id string, extra map[string]any) int {
		t.Helper()
		a := x.answer(t, id)
		body := map[string]any{}
		maps.Copy(body, a.Body)
		maps.Copy(body, extra)
		raw, _ := json.Marshal(body)
		if a.Method == "DELETE" {
			raw = nil
		}
		code, o, _ := f.send(a.Method, a.Path, token, string(raw))
		t.Logf("%s %s: %d %v", a.Method, a.Path, code, o)
		return code
	}
	// Lo que ofrece la lista no da a un agente nada que no tuviera: aceptar y mandar en la cola siguen siendo de una persona.
	for _, x := range []struct {
		thing waitingThing
		id    string
	}{{offer, "aceptar"}, {offer, "rechazar"}, {capped, "quitar_tope"}, {unmatched, "sacar"}} {
		if code := do(agent, x.thing, x.id, nil); code != http.StatusForbidden {
			t.Errorf("un agente pudo %s en %s", x.id, x.thing.Ref)
		}
	}
	if code := do(ana, offer, "contestar", map[string]any{"text": "Gracias"}); code >= 300 {
		t.Fatalf("contestar: %d", code)
	}
	for _, x := range []struct {
		thing waitingThing
		id    string
		extra map[string]any
	}{{offer, "aceptar", nil}, {suggestion, "rechazar", map[string]any{"reason": "No"}}, {capped, "quitar_tope", nil}, {unmatched, "sacar", nil}} {
		if code := do(ana, x.thing, x.id, x.extra); code >= 300 {
			t.Fatalf("%s en %s: %d", x.id, x.thing.Ref, code)
		}
	}
	if left := list(ana); len(left) != 0 {
		t.Fatalf("después de contestar: %v", left)
	}
}

// Una propuesta de alguien de fuera sin contestar espera por quien mantiene, una sola vez; dejarla para después es de la persona
// y solo sobre lo suyo; y lo que está aquí no se repite en los avisos.
func TestWaitingOutsideAndSnooze(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})
	f.a.SetCommunity(api.CommunityTools{Pool: f.pool, Com: community.New(f.pool, f.q)})
	svc := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	f.a.SetTools(api.Tools{Conv: cs, Reviews: review.New(f.q, cs)})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const base = "/api/v1/projects/acme/cerrado"
	all := []authz.Action{authz.UserRead, authz.UserNotifications, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand}
	// «De fuera» es lo de «Esperan respuesta», que pide el permiso de ajustes.
	ana := f.token(t, f.ana, f.ana, append(all, authz.ProjectSettings)...)
	beto := f.token(t, f.beto, f.beto, all...)
	if code, o, _ := f.send("POST", base+"/proposals", beto, `{"title":"De fuera","files":[{"path":"docs/guia.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("propuesta: %d %v", code, o)
	}
	exec(`DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2`, f.priv.ID, f.beto.ID) // ya no es de la casa

	const ref = "propuesta:acme/cerrado:1"
	// Sin ese permiso la ficha la ve como una más que puede unir, no como alguien a quien contestar.
	if got, _, _ := waitingFor(t, f, "/api/v1/user/waiting", f.token(t, f.ana, f.ana, all...)); len(got) != 1 || got[0].Kind != "puedes_unir" {
		t.Fatalf("sin permiso de ajustes: %+v", got)
	}
	things, total, _ := waitingFor(t, f, "/api/v1/user/waiting", ana)
	if total != 1 || len(things) != 1 || things[0].Ref != ref || things[0].Kind != "sin_contestar" || !things[0].Stopped {
		t.Fatalf("la de fuera: %d %+v", total, things)
	}
	if a := things[0].answer(t, "contestar"); a.Path != base+"/proposals/1/comments" {
		t.Fatalf("contestar: %+v", a)
	}
	// Su aviso no se repite en la lista de avisos; lo demás sigue.
	exec(`INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href)
		VALUES ($1, $2, 'propuesta', 'inmediata', 'propuesta #1', 'zzya en la lista', '/acme/cerrado/propuestas/1'),
		       ($1, $2, 'push', 'inmediata', 's', 'zzsolo informa', '/acme/cerrado')`, f.ana.ID, f.priv.ID)
	if _, o, _ := f.send("GET", "/api/v1/user/notifications", ana, ""); strings.Contains(fmt.Sprint(o), "zzya en la lista") || !strings.Contains(fmt.Sprint(o), "zzsolo informa") {
		t.Fatalf("avisos: %v", o)
	}

	snooze := func(token, what, until string) int {
		t.Helper()
		code, _, _ := f.send("PUT", "/api/v1/user/waiting/snooze", token, fmt.Sprintf(`{"ref":%q,"until":%q}`, what, until))
		return code
	}
	if code := snooze(f.token(t, f.bot, f.ana, all...), ref, "1h"); code != http.StatusForbidden {
		t.Errorf("un agente pospone: %d", code)
	}
	if code := snooze(beto, ref, "1h"); code != http.StatusNotFound {
		t.Errorf("posponer lo que no espera por uno: %d", code)
	}
	if code := snooze(ana, ref, "1h"); code != http.StatusOK {
		t.Fatalf("posponer: %d", code)
	}
	if things, total, _ := waitingFor(t, f, "/api/v1/user/waiting", ana); total != 0 || len(things) != 0 {
		t.Fatalf("pospuesta y sigue: %v", refs(things))
	}
	if _, o, _ := f.send("GET", "/api/v1/user/waiting?summary=true", ana, ""); fmt.Sprint(o["snoozed"], o["snoozed_stopped"]) != "1 1" {
		t.Fatalf("la cuenta de lo pospuesto: %v", o)
	}
	if things, _, _ := waitingFor(t, f, "/api/v1/user/waiting?snoozed=true", ana); len(things) != 1 || things[0].Ref != ref {
		t.Fatalf("pospuestas: %v", refs(things))
	}
	if code := snooze(ana, ref, ""); code != http.StatusOK {
		t.Fatalf("despertar: %d", code)
	}
	if _, total, _ := waitingFor(t, f, "/api/v1/user/waiting?project=acme/cerrado&kind=sin_contestar", ana); total != 1 {
		t.Fatalf("de vuelta: %d", total)
	}
	// Quien no lee el proyecto no lo saca con el filtro.
	if code, _, _ := f.send("GET", "/api/v1/user/waiting?project=acme/cerrado", beto, ""); code != http.StatusNotFound {
		t.Errorf("filtro de un proyecto ajeno: %d", code)
	}
	// Contestada, deja de ser alguien de fuera sin contestar (a ana le queda como algo que puede unir).
	if code, o, _ := f.send("POST", base+"/proposals/1/comments", ana, `{"body":"La miro."}`); code >= 300 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	if things, total, _ := waitingFor(t, f, "/api/v1/user/waiting?kind=sin_contestar", ana); total != 0 {
		t.Fatalf("contestada y sigue: %v", refs(things))
	}
}
