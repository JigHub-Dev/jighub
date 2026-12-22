package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// D106 contra jighub entero y un jigd de verdad: el título eliminado desaparece de avisos, eventos, webhooks sin entregar,
// búsqueda y /mcp, también cuando la propuesta ya se unió con él.
func TestTituloEliminadoDePropuestaNoQuedaEnNingunLado(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("demo", map[string]string{"README.md": "# demo\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	jc := jigd.New(jd.Socket)
	srv, err := web.New(ctx, cfg, pool, jc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	bus := live.NewBus()
	hub := notify.New(q, notify.AuthzDirectory{Q: q, A: authz.New(q)}, nil)
	watcher := &live.Watcher{Q: q, JD: jc, Hub: hub, Bus: bus, OrgSlug: cfg.OrgSlug}
	srv.SetVivo(hub, bus, watcher)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE projects SET visibility = 'public' WHERE id = $1", proj.ID); err != nil {
		t.Fatal(err)
	}
	user := func(handle, role string) (store.User, *env) {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		sessions, err := auth.New(pool, q, cfg.BaseURL, false)
		if err != nil {
			t.Fatal(err)
		}
		e := &env{srv: srv, h: srv.Handler(), q: q, pl: pool, service: sessions}
		e.sessionFor(t, u.ID)
		return u, e
	}
	ana, webAna := user("ana", "owner")
	beto, webBeto := user("beto", "")
	_, webCarla := user("carla", "maintainer") // la segunda persona (D111)
	if _, err := pool.Exec(ctx, `INSERT INTO webhooks (org_id, name, url, format, events, secret_sealed, secret_hint)
		VALUES ($1, 'prueba', 'https://example.test/h', 'json', ARRAY['proposal.opened','proposal.updated','proposal.merged','comment.created','land.created','approval.pending'], '\x00', 'abcd')`, org.ID); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	tk := tokens.New(pool, authz.New(q))
	mcpFor := func(u store.User) func(string, map[string]any) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, tokens.CreateInput{Owner: u, Name: "d106-" + u.Handle, Permissions: []authz.Action{authz.ProjectRead, authz.UserRead}})
		if err != nil {
			t.Fatal(err)
		}
		c, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return func(name string, args map[string]any) string {
			t.Helper()
			res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var b strings.Builder
			for _, part := range res.Content {
				if tc, ok := part.(*mcp.TextContent); ok {
					b.WriteString(tc.Text)
				}
			}
			if res.IsError {
				t.Fatalf("%s: %s", name, b.String())
			}
			return b.String()
		}
	}
	mcpAna, mcpBeto := mcpFor(ana), mcpFor(beto)

	const secret = "zzclavesecreta"
	const base = "/equipo/demo/propuestas"
	step := func() {
		t.Helper()
		if err := watcher.Step(ctx, proj); err != nil {
			t.Fatal(err)
		}
	}
	// places son los sitios donde se ve el secreto: tablas (avisos, eventos, webhooks), la búsqueda y /mcp.
	places := func() map[string]bool {
		t.Helper()
		out := map[string]bool{}
		for _, table := range []string{"conv_events", "conv_notices", "events", "notifications", "webhook_deliveries", "trunk_index", "audit_events"} {
			var n int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` x WHERE strpos(x::text, $1) > 0`, secret).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > 0 {
				out[table] = true
			}
		}
		// La consulta es un trozo del secreto: las páginas repiten lo buscado.
		for name, path := range map[string]string{
			"paleta": "/paleta?en=equipo%2Fdemo&q=zzclaves", "buscar": "/buscar?q=zzclaves", "lista": base + "?q=zzclaves",
			"propuesta": base + "/1",
		} {
			if strings.Contains(expect(t, webAna.get(t, path), 200), secret) {
				out[name] = true
			}
		}
		for name, text := range map[string]string{
			"mcp my_work":      mcpAna("my_work", map[string]any{}) + mcpBeto("my_work", map[string]any{}),
			"mcp get_review":   mcpAna("get_review", map[string]any{"project": "equipo/demo", "proposal": 1}),
			"mcp trunk_status": mcpAna("trunk_status", map[string]any{"project": "equipo/demo"}),
		} {
			if strings.Contains(text, secret) {
				out[name] = true
			}
		}
		return out
	}

	step()
	expect(t, webBeto.postForm(t, base, url.Values{"titulo": {secret}, "descripcion": {"cuerpo"}, "modo": {"archivo"}, "ruta": {"guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}}), http.StatusSeeOther)
	expect(t, webAna.postForm(t, base+"/1/comentarios", url.Values{"body": {"Gracias"}}), http.StatusSeeOther)
	expect(t, webBeto.postForm(t, base+"/1/comentarios", url.Values{"body": {"De nada"}}), http.StatusSeeOther)
	merged := webAna.postSeen(t, base+"/1/unir", url.Values{"version": {"1"}, "titulo": {secret}})
	expect(t, merged, http.StatusSeeOther)
	step()
	// El aviso de una aprobación de zona pendiente, como lo publica watcher.go con el motivo del mismo @N.
	var motive string
	if err := pool.QueryRow(ctx, "SELECT motive FROM trunk_index WHERE project_id = $1 ORDER BY tx DESC LIMIT 1", proj.ID).Scan(&motive); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Publish(ctx, notify.Event{Project: proj, OrgSlug: "equipo", Kind: notify.KindApproval, Actor: "robot", Subject: "a-1",
		Title: "a-1 espera aprobación en equipo/demo", Body: motive, Href: "/equipo/demo/aprobaciones", Key: "aprobacion:prueba:a-1"}); err != nil {
		t.Fatal(err)
	}
	var tx string
	if err := pool.QueryRow(ctx, "SELECT merged_tx::text FROM proposals WHERE project_id = $1 AND number = 1", proj.ID).Scan(&tx); err != nil {
		t.Fatalf("no se unió: %v (%s)", err, merged.Header().Get("Location"))
	}
	expect(t, webAna.postForm(t, base+"/1/titulo", url.Values{"titulo": {"limpio"}}), http.StatusSeeOther)

	before := places()
	t.Logf("antes: %v", before)
	for _, want := range []string{"conv_events", "events", "notifications", "webhook_deliveries"} {
		if !before[want] {
			t.Errorf("la prueba no dejó copia en %s", want)
		}
	}
	if before["trunk_index"] {
		t.Error("el título entró en el motivo del @N: jig no se puede reescribir")
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries WHERE state = 'pending' AND strpos(payload::text, $1) > 0`, secret).Scan(&pending); err != nil || pending < 3 {
		t.Fatalf("entregas sin mandar con el título: %d %v", pending, err)
	}

	var event string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM conv_events WHERE kind = 'renamed' AND data->>'from' = $1`, secret).Scan(&event); err != nil {
		t.Fatal(err)
	}
	// Antes de pulsar, la confirmación avisa de que un título copiado antes sigue en el @N de la unión.
	expect(t, webAna.get(t, base+"/1/titulos"), 200, "puede seguir en el historial del proyecto", `href="/equipo/demo/cambio/`+tx+`"`, "cámbiala")
	// Quien modera confirma quién es y elimina lo ajeno.
	form := url.Values{"cambio": {event}, "campo": {"from"}, "confirmar": {"si"}}
	expect(t, webAna.postForm(t, base+"/1/titulos/borrar", form), http.StatusSeeOther)
	if !places()["conv_events"] {
		t.Fatal("una sola persona eliminó el título de otra")
	}
	expect(t, webCarla.postForm(t, base+"/1/titulos/borrar", form), http.StatusSeeOther)
	left := places()
	t.Logf("después: %v", left)
	if len(left) > 0 {
		t.Errorf("el título sigue en: %v", left)
	}
	for _, typ := range []string{"land.created", "approval.pending"} {
		var motives int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries WHERE state = 'pending' AND event_type = $1 AND payload->'data'->>'motive' LIKE 'Unir %(propuesta #1 de @beto%'`, typ).Scan(&motives); err != nil || motives != 1 {
			t.Errorf("%s sin mandar, con el motivo sin título: %d %v", typ, motives, err)
		}
	}
	// Lo que jig tiene no se puede cambiar: por eso el título no llegó a la ficha del @N de la unión.
	if strings.Contains(mcpAna("trunk_status", map[string]any{"project": "equipo/demo", "change": toUint(t, tx)}), secret) {
		t.Errorf("la ficha del @%s lleva el título", tx)
	}
}

func toUint(t *testing.T, s string) uint64 {
	t.Helper()
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
