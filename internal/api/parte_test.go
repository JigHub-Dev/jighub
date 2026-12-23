package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/user/swarm-report/seen"] = struct{ api, web string }{"user.notifications", "la propia marca, con el botón «Marcar como visto»"}
	escrituras["POST /api/v1/projects/{org}/{project}/swarm/report/seen"] = struct{ api, web string }{"user.notifications", "la propia marca; además, ser miembro"}
}

// El parte del enjambre: un miembro ve lo que espera, lo atascado y lo que pasó en el periodo, incluida la tarea de la cola
// que se terminó; leerlo no lo marca; marcado, el siguiente empieza ahí. Quien no es miembro no ve nada de ese proyecto.
func TestSwarmReport(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const change = `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, $2, 0, $3, $4, $5, $6, 't', 'd', 1, false, now() - make_interval(hours => $7))`
	run(change, f.priv.ID, 1, "land", nil, "claude-ana", "arreglar el cobro nocturno", 3)
	run(change, f.priv.ID, 2, "revert", 1, "jigd", "rompía TestLogin", 2)
	run(change, f.priv.ID, 3, "land", nil, "claude-ana", "cambio de la semana pasada", 100)
	run(`INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens)
		VALUES ($1, $2, 'k', current_date, 'm', 100, 20, 0, 0)`, f.priv.ID, f.bot.ID)
	run(`INSERT INTO project_halts (project_id, halted_by, reason) VALUES ($1, $2, 'en bucle')`, f.priv.ID, f.ana.ID)

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead, authz.UserNotifications)
	// Una tarea de la cola que se cierra queda apuntada como terminada.
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea de la cola"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	run(`INSERT INTO issue_queue (issue_id, project_id, holder, holder_user, holder_owner, taken_at, expires_at)
		SELECT id, project_id, 'claude-ana', $2, $3, now(), now() + interval '1 hour' FROM issues WHERE project_id = $1 AND number = 1`, f.priv.ID, f.bot.ID, f.ana.ID)
	if code, obj, _ := f.send("PATCH", priv+"/issues/1", ana, `{"state":"closed"}`); code != 200 {
		t.Fatalf("cerrar: %d %v", code, obj)
	}

	read := func(path, token string) (int, map[string]any, string) {
		code, obj, _, _ := f.get(path, token)
		raw, _ := json.Marshal(obj)
		return code, obj, string(raw)
	}
	code, obj, raw := read(priv+"/swarm/report", ana)
	if code != 200 || obj["basis"] != "dia" {
		t.Fatalf("miembro: %d %s", code, raw)
	}
	for _, s := range []string{`"halted"`, `"held_change"`, `"approval"`, `"red"`, "en bucle", "arreglar el cobro nocturno", "rompía TestLogin", "Tarea de la cola", `"tokens":120`, `"conflict"`} {
		if !strings.Contains(raw, s) {
			t.Errorf("falta %q en %s", s, raw)
		}
	}
	if strings.Contains(raw, "cambio de la semana pasada") {
		t.Errorf("entró algo de fuera del periodo: %s", raw)
	}
	project := obj["projects"].([]any)[0].(map[string]any)
	if project["lands"].(float64) != 1 || project["reverts"].(float64) != 1 {
		t.Errorf("cuentas: %v", project)
	}
	if _, _, raw := read(priv+"/swarm/report?hours=200", ana); !strings.Contains(raw, "cambio de la semana pasada") {
		t.Errorf("200 horas: %s", raw)
	}
	for _, bad := range []string{"?hours=721", "?since=2999-01-01T00:00", "?since=visto&hours=2"} {
		if code, _, _ := read(priv+"/swarm/report"+bad, ana); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, raw := read("/api/v1/user/swarm-report", ana); code != 200 || !strings.Contains(raw, "acme/cerrado") || !strings.Contains(raw, "arreglar el cobro nocturno") {
		t.Fatalf("todos: %d %s", code, raw)
	}

	// Quien no tiene acceso al privado no lo ve por ningún lado; quien no es miembro, tampoco el parte del público.
	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	outside := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead, authz.UserNotifications)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead)
	for name, token := range map[string]string{"sin ser de nada": outside, "de la org, sin el privado": beto} {
		if code, _, _ := read(priv+"/swarm/report", token); code != http.StatusNotFound {
			t.Errorf("%s: privado %d", name, code)
		}
		code, _, raw := read("/api/v1/user/swarm-report", token)
		if code != 200 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "cobro nocturno") {
			t.Errorf("%s: todos %d %s", name, code, raw)
		}
	}
	if code, _, _ := read(pub+"/swarm/report", outside); code != http.StatusForbidden {
		t.Errorf("público sin ser miembro: %d", code)
	}
	if code, obj, _ := f.send("POST", pub+"/swarm/report/seen", outside, `{}`); code != http.StatusForbidden {
		t.Errorf("marcar sin ser miembro: %d %v", code, obj)
	}
	if code, _, _ := read(priv+"/swarm/report", ""); code != http.StatusUnauthorized {
		t.Errorf("anónimo: %d", code)
	}
	if code, _, _ := read("/api/v1/user/swarm-report", f.token(t, f.ana, f.ana, authz.ProjectRead)); code != http.StatusForbidden {
		t.Errorf("sin user.read: %d", code)
	}

	download := func(path, token string) (int, string, string) {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Header().Get("Content-Type"), w.Body.String()
	}
	for _, path := range []string{priv + "/swarm/report/markdown", "/api/v1/user/swarm-report/markdown"} {
		code, kind, body := download(path, ana)
		if code != 200 || !strings.HasPrefix(kind, "text/markdown") || !strings.Contains(body, "INICIO DEL TEXTO AJENO") || !strings.Contains(body, "rompía TestLogin") {
			t.Errorf("%s: %d %s %s", path, code, kind, body)
		}
	}
	if code, _, _ := download(priv+"/swarm/report/markdown", beto); code != http.StatusNotFound {
		t.Errorf("Markdown del privado sin acceso: %d", code)
	}
	if code, _, body := download("/api/v1/user/swarm-report/markdown", beto); code != 200 || strings.Contains(body, "cerrado") || strings.Contains(body, "cobro nocturno") {
		t.Errorf("Markdown de todos sin acceso: %d %s", code, body)
	}

	base := f.servidor(t)
	jh := jhDe(t, base, ana)
	if status, out := jh("enjambre", "parte", "acme/cerrado", "--md"); status != 0 || !strings.Contains(out, "# Mientras no mirabas: acme/cerrado") {
		t.Errorf("jh enjambre parte --md: %d %s", status, out)
	}
	if status, out := jh("enjambre", "parte", "acme/cerrado"); status != 0 || !strings.Contains(out, "rompía TestLogin") || !strings.Contains(out, "Tarea de la cola") {
		t.Errorf("jh enjambre parte: %d %s", status, out)
	}
	if status, out := jhDe(t, base, beto)("enjambre", "parte", "acme/cerrado"); status == 0 || strings.Contains(out, "rompía TestLogin") {
		t.Errorf("jh sin acceso: %d %s", status, out)
	}

	// Un agente marca como mucho lo suyo: la marca de quien responde por él no se mueve.
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserNotifications)
	f.send("POST", "/api/v1/user/swarm-report/seen", bot, `{}`)
	if code, obj, raw := read(priv+"/swarm/report", ana); code != 200 || obj["basis"] == "visto" {
		t.Errorf("la marca de un agente movió la de su responsable: %d %s", code, raw)
	}

	// Leerlo no lo marcó; marcado, el siguiente empieza ahí.
	if code, obj, _ := f.send("POST", "/api/v1/user/swarm-report/seen", ana, `{}`); code != 200 {
		t.Fatalf("marcar: %d %v", code, obj)
	}
	code, obj, raw = read(priv+"/swarm/report", ana)
	if code != 200 || obj["basis"] != "visto" || strings.Contains(raw, "arreglar el cobro nocturno") {
		t.Errorf("tras marcar: %d %s", code, raw)
	}
}

// El informe de un agente: lo ven él, quien responde por él y los miembros del proyecto; dice qué entró, qué le revirtieron y
// por qué y qué dejó a medias. Quien no tiene acceso no distingue a un agente con trabajo de uno que no existe.
func TestAgentReport(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	const priv = "/api/v1/projects/acme/cerrado"
	const report = "/api/v1/agents/claude-ana/report"
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const change = `INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at)
		VALUES ($1, $2, 0, $3, $4, $5, $6, 't', 'd', 1, false, now() - make_interval(hours => $7))`
	run(change, f.priv.ID, 1, "land", nil, "claude-ana", "arreglar el cobro nocturno", 3)
	run(change, f.priv.ID, 2, "revert", 1, "jigd", "rompía TestLogin", 2)
	run(change, f.priv.ID, 3, "land", nil, "otro-agente", "esto es de otro", 2)
	run(`INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) VALUES ($1, '', 1, $2, 'token')`, f.priv.ID, f.bot.ID)

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea a medias"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	run(`INSERT INTO issue_queue (issue_id, project_id, holder, holder_user, holder_owner, taken_at, expires_at)
		SELECT id, project_id, 'claude-ana', $2, $3, now(), now() + interval '1 hour' FROM issues WHERE project_id = $1 AND number = 1`, f.priv.ID, f.bot.ID, f.ana.ID)

	run(`UPDATE users SET halted_at = now(), halt_reason = 'frenado de prueba' WHERE id = $1`, f.bot.ID)

	read := func(path, token string) (int, string) {
		code, obj, _, _ := f.get(path, token)
		raw, _ := json.Marshal(obj)
		return code, string(raw)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead)
	// Los frenos puestos son de él y de quien responde por él con account.sessions; ser miembro no basta.
	if _, raw := read(report, bot); !strings.Contains(raw, "frenado de prueba") {
		t.Errorf("el agente no ve su freno: %s", raw)
	}
	if _, raw := read(report, ana); strings.Contains(raw, "frenado de prueba") {
		t.Errorf("un token sin account.sessions enseña el freno: %s", raw)
	}
	for name, token := range map[string]string{"un miembro": ana, "el propio agente": bot} {
		code, raw := read(report, token)
		if code != 200 {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
		// Entró, le revirtieron y por qué, y a medias: la tarea tomada, la carpeta, la aprobación y lo retenido.
		for _, s := range []string{`"lands":1`, "arreglar el cobro nocturno", "rompía TestLogin", "Tarea a medias", "arreglar el login", `"conflict"`, "@5"} {
			if !strings.Contains(raw, s) {
				t.Errorf("%s: falta %q en %s", name, s, raw)
			}
		}
		for _, s := range []string{"esto es de otro", "codex-lejos", "migrar datos"} {
			if strings.Contains(raw, s) {
				t.Errorf("%s: se coló %q en %s", name, s, raw)
			}
		}
	}

	// Sin acceso al proyecto: la misma respuesta que para un agente que no existe.
	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	outside := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead)
	for name, token := range map[string]string{"sin ser de nada": outside, "de la org, sin el privado": beto} {
		for _, path := range []string{report, report + "/markdown", "/api/v1/agents/no-existe/report"} {
			if code, raw := read(path, token); code != http.StatusNotFound || strings.Contains(raw, "cobro") {
				t.Errorf("%s: %s %d %s", name, path, code, raw)
			}
		}
	}
	if code, _ := read(report, ""); code != http.StatusUnauthorized {
		t.Errorf("anónimo: %d", code)
	}
	if code, _ := read("/api/v1/agents/ana/report", ana); code != http.StatusNotFound {
		t.Errorf("una persona no tiene informe: %d", code)
	}
	if code, _ := read(report+"?hours=721", ana); code != http.StatusUnprocessableEntity {
		t.Errorf("periodo: %d", code)
	}

	jh := jhDe(t, f.servidor(t), ana)
	if status, out := jh("agente", "informe", "claude-ana"); status != 0 || !strings.Contains(out, "rompía TestLogin") || !strings.Contains(out, "Tarea a medias") {
		t.Errorf("jh agente informe: %d %s", status, out)
	}
	if status, out := jh("agente", "informe", "claude-ana", "--md"); status != 0 || !strings.Contains(out, "# Informe del agente claude-ana") || !strings.Contains(out, "INICIO DEL TEXTO AJENO") {
		t.Errorf("jh agente informe --md: %d %s", status, out)
	}
}

// La línea de tiempo del informe: lo anotado de la cola y los frenos, preguntas, recados, congelaciones, pausas y los ratos sin
// señales, cada cosa con su permiso. Los frenos de cuenta no los ve un miembro que no responde por el agente.
func TestAgentTimeline(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	run := func(query string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`UPDATE users SET created_at = now() - interval '2 days' WHERE id = $1`, f.bot.ID)
	const event = `INSERT INTO events (project_id, kind, title, data, dedupe_key, created_at)
		VALUES ($1, $2, 'x', $3::jsonb || jsonb_build_object('agent_id', ($4::uuid)::text), $5, now() - make_interval(hours => $6))`
	run(event, f.priv.ID, "queue.taken", `{"number": 7}`, f.bot.ID, "l1", 9)
	run(event, f.priv.ID, "agent.stuck", `{}`, f.bot.ID, "l2", 8)
	run(event, f.priv.ID, "agent.stopped", `{"reason": "budget"}`, f.bot.ID, "l3", 7)
	run(event, f.priv.ID, "agent.stopped", `{"reason": "outside_hours"}`, f.bot.ID, "l4", 6)
	run(`INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason) VALUES ($1, now() - interval '5 hours', now() - interval '4 hours', 'cierre de mes')`, f.priv.ID)
	run(`INSERT INTO agent_questions (project_id, agent, asker, owner, question, blocked, state, created_at, expires_at, closed_at)
		VALUES ($1, 'claude-ana', $2, $3, 'borro la tabla vieja', true, 'answered', now() - interval '4 hours', now() + interval '1 day', now() - interval '3 hours')`,
		f.priv.ID, f.bot.ID, f.ana.ID)
	run(`INSERT INTO agent_errands (project_id, account, agent, body, author, author_name, relation, created_at, expires_at)
		VALUES ($1, $2, 'claude-ana', 'deja la migración', $3, 'ana', 'responsable', now() - interval '2 hours', now() + interval '1 day')`,
		f.priv.ID, f.bot.ID, f.ana.ID)
	run(`INSERT INTO audit_events (at, action, resource_kind, resource_id, result, detail)
		VALUES (now() - interval '11 hours', 'agent.paused', 'agent', 'claude-ana', 'ok', '{"motivo": "pausa de prueba"}'),
		       (now() - interval '10 hours', 'agent.unpaused', 'agent', 'claude-ana', 'ok', '{}')`)

	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead)
	read := func(token string) string {
		code, obj, _, _ := f.get("/api/v1/agents/claude-ana/report", token)
		raw, _ := json.Marshal(obj)
		if code != 200 {
			t.Fatalf("informe: %d %s", code, raw)
		}
		return string(raw)
	}
	for who, raw := range map[string]string{"un miembro": read(ana), "el propio agente": read(bot)} {
		for _, s := range []string{"tomó de la cola #7", "dijo que estaba atascado", "presupuesto de tokens", "cierre de mes",
			"borro la tabla vieja", "sin señales", "timeline_notes"} {
			if !strings.Contains(raw, s) {
				t.Errorf("%s: falta %q en %s", who, s, raw)
			}
		}
	}
	member, own := read(ana), read(bot)
	for _, s := range []string{"pausa de prueba", "fuera de su horario"} {
		if strings.Contains(member, s) {
			t.Errorf("un miembro ve un freno de cuenta: %q en %s", s, member)
		}
		if !strings.Contains(own, s) {
			t.Errorf("el agente no ve %q en %s", s, own)
		}
	}
	// El recado lo ve quien lo mandó y el agente.
	for who, raw := range map[string]string{"quien lo mandó": member, "el agente": own} {
		if !strings.Contains(raw, "deja la migración") {
			t.Errorf("%s no ve el recado: %s", who, raw)
		}
	}
	jh := jhDe(t, f.servidor(t), ana)
	if status, out := jh("agente", "informe", "claude-ana"); status != 0 || !strings.Contains(out, "Línea de tiempo") || !strings.Contains(out, "sin señales") {
		t.Errorf("jh agente informe: %d %s", status, out)
	}
	if status, out := jh("agente", "informe", "claude-ana", "--md"); status != 0 || !strings.Contains(out, "## Línea de tiempo") {
		t.Errorf("jh agente informe --md: %d %s", status, out)
	}

	// Quien no es del proyecto no saca nada.
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.UserRead)
	code, obj, _, _ := f.get("/api/v1/agents/claude-ana/report", beto)
	if raw, _ := json.Marshal(obj); code != http.StatusNotFound || strings.Contains(string(raw), "cierre de mes") {
		t.Errorf("sin acceso: %d %s", code, raw)
	}
}
