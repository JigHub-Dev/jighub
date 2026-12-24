package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/aparatos"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminalid"
)

func init() {
	const web = "sesión propia, o de un agente a tu cargo o de tu organización (dueña); para cerrar algo hay que verlo"
	escrituras["DELETE /api/v1/user/sessions/{kind}/{id}"] = struct{ api, web string }{"account.sessions", web}
	escrituras["POST /api/v1/user/sessions/close-all"] = struct{ api, web string }{"account.sessions", web}
}

// Cada quien ve y cierra lo suyo y lo de sus agentes; lo ajeno no sale y contesta como lo que no existe.
func TestSesionesYAparatosSoloLosPropios(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc,
		Sessions: aparatos.New(m.pool, authz.New(m.q))})

	orgBot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot de Acme", ResponsibleOrgID: &m.org.ID, CreatedBy: &m.olga.ID})
	if err != nil {
		t.Fatal(err)
	}
	web := func(u store.User, device string) string {
		id := uuid.New()
		if err := m.q.CreateSession(ctx, store.CreateSessionParams{ID: id, TokenHash: []byte("sesion-" + id.String()), UserID: u.ID,
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}, UserAgent: device, Ip: "198.51.100.7", Device: device}); err != nil {
			t.Fatal(err)
		}
		return id.String()
	}
	term, err := m.q.GetOAuthAppByClientID(ctx, terminalid.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	machine := func(u store.User, name string) string {
		g, err := m.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: term.ID, UserID: u.ID, Scopes: []string{"project.read"},
			Jkt: "jkt-" + name, ApprovedBy: &u.ID, Machine: name})
		if err != nil {
			t.Fatal(err)
		}
		return g.ID.String()
	}
	perms := []authz.Action{authz.ProjectRead, authz.UserRead, authz.AccountSessions}
	ana := m.token(t, m.ana, m.ana, perms...)
	beto := m.token(t, m.beto, m.beto, perms...)
	olga := m.token(t, m.olga, m.olga, perms...)
	mara := m.token(t, m.mara, m.mara, perms...)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead) // sin account.sessions: un agente no lo necesita para lo suyo
	orgBotToken := m.token(t, orgBot, m.olga, authz.ProjectRead, authz.UserRead)
	anaWeb, anaJh, botWeb := web(m.ana, "Portátil de Ana"), machine(m.ana, "mini de Ana"), web(m.bot, "Navegador del bot")

	const route = "/api/v1/user/sessions"
	list := func(token string) (ids []string, raw string) {
		code, obj, _ := m.send("GET", route, token, "")
		if code != http.StatusOK {
			t.Fatalf("listar: %d %v", code, obj)
		}
		for _, x := range obj["sessions"].([]any) {
			ids = append(ids, x.(map[string]any)["id"].(string))
		}
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return ids, string(b)
	}
	has := func(ids []string, id string) bool { return slices.Contains(ids, id) }
	alive := func(table, id string) bool {
		q := map[string]string{
			"sessions":     `SELECT count(*) FROM sessions WHERE id = $1`,
			"oauth_grants": `SELECT count(*) FROM oauth_grants WHERE id = $1 AND revoked_at IS NULL`,
		}[table]
		var n int
		if err := m.pool.QueryRow(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	works := func(token string) bool {
		code, _, _ := m.send("GET", "/api/v1/user", token, "")
		return code == http.StatusOK
	}

	// Sin el permiso, el token de una persona no mira ni cierra.
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	if code, obj, _ := m.send("GET", route, plain, ""); code != http.StatusForbidden {
		t.Fatalf("sin permiso: %d %v", code, obj)
	}
	if code, obj, _ := m.send("DELETE", route+"/web/"+anaWeb, plain, ""); code != http.StatusForbidden || !alive("sessions", anaWeb) {
		t.Fatalf("cerrar sin permiso: %d %v", code, obj)
	}

	anaIDs, raw := list(ana)
	for _, id := range []string{anaWeb, anaJh, botWeb} {
		if !has(anaIDs, id) {
			t.Fatalf("Ana no ve %s: %s", id, raw)
		}
	}
	for _, secret := range []string{ana, bot, plain} {
		if strings.Contains(raw, secret) {
			t.Fatal("la lista enseña el valor de un token")
		}
	}
	if strings.Contains(raw, "bot-acme") || strings.Contains(raw, `"account":"beto"`) {
		t.Fatalf("Ana ve lo ajeno: %s", raw)
	}

	// Otra cuenta no lo ve ni lo cierra, y contesta igual que si no existiera.
	betoIDs, betoRaw := list(beto)
	for _, id := range anaIDs {
		if has(betoIDs, id) {
			t.Fatalf("Beto ve %s: %s", id, betoRaw)
		}
	}
	for _, x := range [][2]string{{"web", anaWeb}, {"jh", anaJh}, {"web", botWeb}} {
		if code, obj, _ := m.send("DELETE", route+"/"+x[0]+"/"+x[1], beto, ""); code != http.StatusNotFound {
			t.Fatalf("Beto cierra %v: %d %v", x, code, obj)
		}
	}
	for _, who := range []string{"ana", "claude-ana", "bot-acme"} {
		if code, obj, _ := m.send("POST", route+"/close-all", beto, `{"account":"`+who+`"}`); code != http.StatusNotFound {
			t.Fatalf("Beto cierra todo lo de %s: %d %v", who, code, obj)
		}
	}
	if !alive("sessions", anaWeb) || !alive("oauth_grants", anaJh) || !works(ana) || !works(bot) {
		t.Fatal("se cerró algo ajeno")
	}

	// Lo del agente de una organización lo ve su dueña, no quien solo la mantiene.
	if _, r := list(olga); !strings.Contains(r, "bot-acme") || strings.Contains(r, "claude-ana") {
		t.Fatalf("dueña: %s", r)
	}
	if _, r := list(mara); strings.Contains(r, "bot-acme") {
		t.Fatalf("mantenedora: %s", r)
	}

	// Un agente ve lo suyo y nada de quien responde por él.
	botIDs, botRaw := list(bot)
	if !has(botIDs, botWeb) || has(botIDs, anaWeb) || has(botIDs, anaJh) || strings.Contains(botRaw, `"account":"ana"`) {
		t.Fatalf("el agente: %s", botRaw)
	}
	if code, obj, _ := m.send("DELETE", route+"/web/"+anaWeb, bot, ""); code != http.StatusNotFound || !alive("sessions", anaWeb) {
		t.Fatalf("el agente cierra lo de su responsable: %d %v", code, obj)
	}
	if code, obj, _ := m.send("POST", route+"/close-all", bot, `{"account":"ana"}`); code != http.StatusNotFound {
		t.Fatalf("el agente cierra todo lo de su responsable: %d %v", code, obj)
	}
	other := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	if code, obj, _ := m.send("POST", route+"/close-all", bot, `{}`); code != http.StatusOK || obj["closed"].(float64) != 2 || obj["note"] != nil {
		t.Fatalf("el agente cierra lo suyo: %d %v", code, obj)
	}
	if works(other) || !works(bot) || alive("sessions", botWeb) || !works(ana) || !alive("sessions", anaWeb) || !works(orgBotToken) {
		t.Fatal("cerrar lo del agente tocó otra cosa o dejó lo suyo abierto")
	}

	// La responsable cierra una cosa de su agente, y todo lo propio menos la credencial con la que pide.
	botWeb2 := web(m.bot, "Otro del bot")
	if code, obj, _ := m.send("DELETE", route+"/web/"+botWeb2, ana, ""); code != http.StatusNoContent || alive("sessions", botWeb2) {
		t.Fatalf("cerrar la del agente: %d %v", code, obj)
	}
	code, obj, _ := m.send("POST", route+"/close-all", ana, `{}`)
	if code != http.StatusOK {
		t.Fatalf("cerrar todo: %d %v", code, obj)
	}
	if note, _ := obj["note"].(string); !strings.Contains(note, "siguen activos") || !strings.Contains(note, "/ajustes/agentes") {
		t.Fatalf("no dice que los agentes siguen: %v", obj)
	}
	if !works(ana) || works(plain) || alive("sessions", anaWeb) || alive("oauth_grants", anaJh) || !works(bot) || !works(beto) {
		t.Fatal("cerrar todo lo propio: quedó algo abierto o se llevó lo que no era")
	}
}
