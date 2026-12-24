package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

// «Mientras no mirabas»: la página de todos y la de un proyecto pintan como texto lo que escribió un agente, marcar como visto
// mueve el principio del periodo y quien no es miembro no ve nada.
func TestSwarmReportPages(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		SELECT id, 900, 899, 'land', 'claude-ana', 'motivo del parte <script>x</script>', 't', 'd', 1, false, now() - interval '1 minute' FROM projects WHERE slug = 'jig'`)

	const all, one = "/hoy/enjambre", "/equipo/jig/enjambre/parte"
	for _, path := range []string{all, one} {
		page := expect(t, e.get(t, path), http.StatusOK, "Mientras no mirabas", "motivo del parte &lt;script&gt;", "Marcar como visto")
		if strings.Contains(page, "<script>x") {
			t.Errorf("%s pinta el texto ajeno como HTML", path)
		}
		expect(t, e.get(t, path+"?horas=5000"), http.StatusOK, "El periodo no vale")
		w := e.get(t, path+"/markdown?horas=2")
		expect(t, w, http.StatusOK, "# Mientras no mirabas", "INICIO DEL TEXTO AJENO", "motivo del parte")
		if kind := w.Header().Get("Content-Type"); !strings.HasPrefix(kind, "text/markdown") {
			t.Errorf("%s: %s", path, kind)
		}
	}
	if w := e.cpost(t, one+"/visto", url.Values{"hasta": {time.Now().UTC().Format(time.RFC3339)}}); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar: %d", w.Code)
	}
	if page := body(e.get(t, one)); strings.Contains(page, "motivo del parte") {
		t.Error("tras marcarlo como visto sigue saliendo")
	}

	nora, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	w := e.get(t, one+"?horas=24")
	if page := body(w); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound || strings.Contains(page, "motivo del parte") {
		t.Errorf("quien no es miembro: %d", w.Code)
	}
	if w := e.get(t, one+"/markdown"); w.Code == http.StatusOK {
		t.Errorf("quien no es miembro lo baja: %d", w.Code)
	}
	if page := body(e.get(t, all+"/markdown?horas=24")); strings.Contains(page, "motivo del parte") {
		t.Error("el Markdown de todos enseña un proyecto del que no es miembro")
	}
	if page := body(e.get(t, all+"?horas=24")); strings.Contains(page, "motivo del parte") {
		t.Error("el de todos enseña un proyecto del que no es miembro")
	}
	e.cookie = nil
	if w := e.get(t, all); w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión: %d", w.Code)
	}
}

// El parte lee de jig una sola vez por proyecto la verificación y la cola de land, que también usa el vistazo.
func TestSwarmReportReadsJigOnce(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.mu.Lock()
	lastJigd.ops = nil
	lastJigd.mu.Unlock()
	expect(t, e.get(t, "/hoy/enjambre"), http.StatusOK, "Mientras no mirabas")
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	n := map[string]int{}
	for _, op := range lastJigd.ops {
		n[op]++
	}
	if n["folders"] == 0 || n["verify_status"] != n["folders"] || n["queue"] != n["folders"] {
		t.Errorf("llamadas a jig: %v", n)
	}
}

// El informe de un agente en la web: lo pinta como texto para quien es miembro, se baja en Markdown y quien no tiene acceso
// recibe un 404.
func TestAgentReportPage(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-informe", DisplayName: "Bot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
		SELECT id, 901, 900, 'land', 'bot-informe', 'motivo del informe <script>x</script>', 't', 'd', 1, false, now() - interval '1 minute' FROM projects WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO change_authorship (project_id, trunk, tx, author_id, source) SELECT id, '', 901, $1, 'token' FROM projects WHERE slug = 'jig'`, bot.ID)

	const page = "/agentes/bot-informe/informe"
	got := expect(t, e.get(t, page), http.StatusOK, "Informe de @bot-informe", "motivo del informe &lt;script&gt;")
	if strings.Contains(got, "<script>x") {
		t.Error("pinta el texto ajeno como HTML")
	}
	expect(t, e.get(t, page+"?horas=5000"), http.StatusOK, "El periodo no vale")
	expect(t, e.get(t, page+"/markdown"), http.StatusOK, "# Informe del agente bot-informe", "INICIO DEL TEXTO AJENO", "motivo del informe")

	nora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	for _, path := range []string{page, page + "/markdown", "/agentes/no-existe/informe"} {
		w := e.get(t, path)
		if w.Code != http.StatusNotFound || strings.Contains(body(w), "motivo del informe") {
			t.Errorf("sin acceso: %s %d", path, w.Code)
		}
	}
}
