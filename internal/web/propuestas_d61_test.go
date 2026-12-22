package web_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// B8 y D61 contra jighub entero y un jigd de verdad, por los tres caminos: el formulario de la web, la API y /mcp.
func TestPropuestasRutasYModeracionPorLosTresCaminos(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("demo", map[string]string{"README.md": "# demo\n", "main.go": "package main\n", "Docs/a.md": "a\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	user := func(handle string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, beto := user("ana"), user("beto")
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	// beto es de fuera: propone y comenta porque el proyecto es público.
	if _, err := pool.Exec(ctx, "UPDATE projects SET visibility = 'public' WHERE id = $1", proj.ID); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(pool, authz.New(q))
	mint := func(u store.User, perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, tokens.CreateInput{Owner: u, Name: "d61-" + u.Handle, Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	betoTok := mint(beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	session := func(u store.User) *env {
		e := &env{srv: srv, h: srv.Handler(), q: q, pl: pool}
		e.sessionFor(t, u.ID)
		return e
	}
	webAna, webBeto := session(ana), session(beto)

	api := func(path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("POST", ts.URL+"/api/v1/projects/equipo/demo/proposals"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+betoTok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil)
	agent, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(betoTok)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		args["project"] = "equipo/demo"
		res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
	file := func(path string) []map[string]any { return []map[string]any{{"path": path, "content": "nuevo\n"}} }
	webForm := func(title, path string) url.Values {
		return url.Values{"titulo": {title}, "modo": {"archivo"}, "ruta": {path, "", ""}, "contenido": {"nuevo\n", "", ""}}
	}
	const base = "/equipo/demo/propuestas"

	// Una buena de beto por la API: la #1. Cambiar solo las mayúsculas de una carpeta, borrando lo anterior, también entra.
	if code, out := api("", `{"title":"Una guía","body":"Texto original.","files":[{"path":"guia.md","content":"# Guía\n"}]}`); code != 201 {
		t.Fatalf("crear: %d %s", code, out)
	}
	if code, out := api("", `{"title":"Carpeta en minúsculas","base_tx":1,"files":[{"path":"Docs/a.md","delete":true},{"path":"docs/a.md","content":"a\n"}]}`); code != 201 {
		t.Fatalf("renombrar carpeta: %d %s", code, out)
	}

	// B8: las mismas rutas se rechazan por los tres caminos, al crear y al subir una versión.
	for path, want := range map[string]string{"Jig.toml": "se confunde con jig.toml", "readme.md": "mayúsculas o acentos", "DOCS/b.md": "mayúsculas o acentos", "main.go/x": "es un archivo"} {
		expect(t, webBeto.postForm(t, base, webForm("web", path)), http.StatusUnprocessableEntity, want)
		update := webForm("Una guía", path)
		update.Set("version", "1")
		expect(t, webBeto.postForm(t, base+"/1/actualizar", update), http.StatusUnprocessableEntity, want)
		body := `{"version":1,"title":"Una guía","files":[{"path":"` + path + `","content":"x"}]}` // al crear, version no se lee
		for _, to := range []string{"", "/1/versions"} {
			if code, out := api(to, body); code != 422 || !strings.Contains(out, want) {
				t.Errorf("API %q %s: %d %s", to, path, code, out)
			}
		}
		for _, number := range []int{0, 1} {
			if out, bad := call("propose_change", map[string]any{"title": "Una guía", "base_tx": 1, "files": file(path), "proposal": number, "version": 1}); !bad || !strings.Contains(out, want) {
				t.Errorf("MCP %d %s: %v %s", number, path, bad, out)
			}
		}
	}

	// D61. beto comenta mientras la propuesta está libre.
	if code, out := api("/1/comments", `{"body":"Primer comentario."}`); code != 201 {
		t.Fatalf("comentar: %d %s", code, out)
	}
	scalar := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	id := func(number, role string) string {
		return scalar(`SELECT id::text FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = $2 AND role = $3 ORDER BY created_at LIMIT 1`, proj.ID, number, role)
	}
	mine := id("1", "comment")
	// written es lo que la moderación protege: título, estado, versión y descripción.
	written := func(number string) string {
		return scalar(`SELECT p.title || '|' || p.state || '|' || p.rev || '|' || (SELECT body FROM conv_comments WHERE id = $3::uuid)
			FROM proposals p WHERE p.project_id = $1 AND p.number = $2::int`, proj.ID, number, id(number, "description"))
	}
	comments := func() string {
		return scalar(`SELECT string_agg(body, '|' ORDER BY body) FROM conv_comments
			WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'comment' AND deleted_at IS NULL`, proj.ID)
	}
	patch := func(number, token, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest("PATCH", ts.URL+"/api/v1/projects/equipo/demo/proposals/"+number, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	number := map[string]int{"1": 1, "3": 3}
	version := func(rev string) string {
		return `{"version":` + rev + `,"title":"Otro título","files":[{"path":"guia.md","content":"# Guía 2\n"}]}`
	}
	// Quien es de fuera tiene 30 intentos cada 10 minutos y la prueba gasta más: se borran los contados.
	forget := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, "DELETE FROM proposal_attempts"); err != nil {
			t.Fatal(err)
		}
	}
	// noRewrite: beto no cambia título ni descripción por ningún camino, ni reabre.
	noRewrite := func(state, n string) {
		t.Helper()
		forget()
		before, desc, at := written(n), id(n, "description"), base+"/"+n
		webBeto.postForm(t, at+"/titulo", url.Values{"titulo": {"reescrito"}})
		webBeto.postForm(t, at+"/descripcion", url.Values{"body": {"reescrita"}})
		webBeto.postForm(t, at+"/comentarios/"+desc+"/editar", url.Values{"body": {"reescrita"}})
		rev := strings.Split(before, "|")[2] // con la versión de ahora: lo que la para es la moderación, no la versión
		update := webForm("Otro título", "guia.md")
		update.Set("version", rev)
		webBeto.postForm(t, at+"/actualizar", update)
		webBeto.postForm(t, at+"/reabrir", url.Values{})
		for _, body := range []string{`{"title":"por la API"}`, `{"body":"por la API"}`} {
			if code, out := patch(n, betoTok, body); code != 403 || !strings.Contains(out, `"locked"`) {
				t.Errorf("%s, PATCH %s: %d %s", state, body, code, out)
			}
		}
		if code, out := api("/"+n+"/versions", version(rev)); code < 400 || strings.Contains(out, "version_") {
			t.Errorf("%s, versión por API: %d %s", state, code, out)
		}
		for _, args := range []map[string]any{{"title": "por MCP"}, {"body": "por MCP"}, {"title": "Otro título", "base_tx": 1, "files": file("guia.md")}} {
			args["proposal"] = number[n]
			args["version"], _ = strconv.Atoi(rev)
			if out, bad := call("propose_change", args); !bad {
				t.Errorf("%s, MCP %v: %s", state, args, out)
			}
		}
		if code, out := api("/"+n+"/reopen", `{}`); code < 400 {
			t.Errorf("%s, reabrir por API: %d %s", state, code, out)
		}
		if after := written(n); after != before {
			t.Errorf("%s: cambió\nantes   %s\ndespués %s", state, before, after)
		}
		page := body(webBeto.get(t, at))
		// Con las comillas: «…/titulos» (eliminar un título anterior propio) sí se ofrece.
		if strings.Contains(page, at+`/titulo"`) || strings.Contains(page, at+"/descripcion") {
			t.Errorf("%s: la página todavía ofrece cambiar el título o la descripción", state)
		}
	}
	edit := base + "/1/comentarios/" + mine + "/editar"

	// Bloqueada: nada.
	lock := url.Values{"tipo": {"proposal"}, "clave": {"1"}}
	if w := webAna.postForm(t, "/equipo/demo/conversacion/bloqueo", lock); w.Code != http.StatusSeeOther {
		t.Fatalf("bloquear: %d", w.Code)
	}
	before := comments()
	if code, out := api("/1/comments", `{"body":"por la API"}`); code != 403 || !strings.Contains(out, `"locked"`) {
		t.Errorf("bloqueada, comentar por API: %d %s", code, out)
	}
	if out, bad := call("comment", map[string]any{"proposal": 1, "body": "por MCP"}); !bad {
		t.Errorf("bloqueada, comentar por MCP: %s", out)
	}
	webBeto.postForm(t, base+"/1/comentarios", url.Values{"body": {"por la web"}})
	webBeto.postForm(t, edit, url.Values{"body": {"editado"}})
	if after := comments(); after != before {
		t.Errorf("bloqueada, comentarios: %s -> %s", before, after)
	}
	noRewrite("bloqueada", "1")
	lock.Set("accion", "desbloquear")
	webAna.postForm(t, "/equipo/demo/conversacion/bloqueo", lock)

	// Cerrada por quien mantiene: comenta y sigue corrigiendo título y descripción, pero no reabre ni sube versiones.
	expect(t, webAna.postForm(t, base+"/1/cerrar", url.Values{}), http.StatusSeeOther)
	if code, out := api("/1/comments", `{"body":"¿Por qué? (API)"}`); code != 201 {
		t.Errorf("cerrada, comentar por API: %d %s", code, out)
	}
	if out, bad := call("comment", map[string]any{"proposal": 1, "body": "¿Por qué? (MCP)"}); bad {
		t.Errorf("cerrada, comentar por MCP: %s", out)
	}
	webBeto.postForm(t, base+"/1/comentarios", url.Values{"body": {"¿Por qué? (web)"}})
	webBeto.postForm(t, edit, url.Values{"body": {"Primer comentario, corregido."}})
	for _, want := range []string{"(API)", "(MCP)", "(web)", "corregido"} {
		if got := comments(); !strings.Contains(got, want) {
			t.Errorf("cerrada: falta %s en %s", want, got)
		}
	}
	expect(t, webBeto.get(t, base+"/1"), http.StatusOK, `action="`+base+`/1/titulo"`, `action="`+base+`/1/descripcion"`)
	is := func(want string) {
		t.Helper()
		if got := written("1"); got != want {
			t.Errorf("cerrada: %s, se esperaba %s", got, want)
		}
	}
	expect(t, webBeto.postForm(t, base+"/1/titulo", url.Values{"titulo": {"Título web"}}), http.StatusSeeOther)
	expect(t, webBeto.postForm(t, base+"/1/descripcion", url.Values{"body": {"Texto web."}}), http.StatusSeeOther)
	is("Título web|closed|1|Texto web.")
	if code, out := patch("1", betoTok, `{"title":"Título API","body":"Texto API."}`); code != 200 {
		t.Errorf("cerrada, PATCH: %d %s", code, out)
	}
	is("Título API|closed|1|Texto API.")
	if out, bad := call("propose_change", map[string]any{"proposal": 1, "title": "Título MCP", "body": "Texto MCP."}); bad {
		t.Errorf("cerrada, MCP: %s", out)
	}
	is("Título MCP|closed|1|Texto MCP.")
	// Lo anterior queda a la vista: la descripción en su historial y el título en la conversación.
	history := body(webBeto.get(t, base+"/1/comentarios/"+id("1", "description")+"/historial"))
	for _, want := range []string{"Texto original.", "Texto web.", "Texto API."} {
		if !strings.Contains(history, want) {
			t.Errorf("historial de la descripción: falta %q", want)
		}
	}
	expect(t, webBeto.get(t, base+"/1"), http.StatusOK, "cambió el título de «Una guía» a «Título web»", "de «Título API» a «Título MCP»")
	webBeto.postForm(t, base+"/1/reabrir", url.Values{})
	if code, out := api("/1/reopen", `{}`); code < 400 || !strings.Contains(out, "dilo en un comentario") {
		t.Errorf("cerrada, reabrir: %d %s", code, out)
	}
	if code, out := api("/1/versions", version("1")); code < 400 || strings.Contains(out, "version_") {
		t.Errorf("cerrada, versión: %d %s", code, out)
	}
	is("Título MCP|closed|1|Texto MCP.")

	// Y si además se bloquea, nada; borrar lo propio sí, y quien tiene triaje sigue comentando.
	lock.Del("accion")
	webAna.postForm(t, "/equipo/demo/conversacion/bloqueo", lock)
	noRewrite("cerrada y bloqueada", "1")
	expect(t, webBeto.postForm(t, base+"/1/comentarios/"+mine+"/borrar", url.Values{}), http.StatusSeeOther)
	if n := scalar(`SELECT count(*)::text FROM conv_comments WHERE id = $1::uuid AND deleted_at IS NOT NULL`, mine); n != "1" {
		t.Error("no pudo borrar su comentario")
	}
	webAna.postForm(t, base+"/1/comentarios", url.Values{"body": {"Cierro por ahora."}})
	if n := scalar(`SELECT count(*)::text FROM conv_comments WHERE project_id = $1 AND body = 'Cierro por ahora.'`, proj.ID); n != "1" {
		t.Error("quien mantiene no pudo comentar")
	}

	// Ya unida: título y descripción son el registro de lo que entró. Comentar sí.
	forget()
	if code, out := api("", `{"title":"Para unir","body":"Lo que entra.","files":[{"path":"unida.md","content":"x\n"}]}`); code != 201 {
		t.Fatalf("crear la tercera: %d %s", code, out)
	}
	anaTok := mint(ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/projects/equipo/demo/proposals/3/merge", strings.NewReader(`{"version":1}`))
	req.Header.Set("Authorization", "Bearer "+anaTok)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	merged, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("unir: %d %s", res.StatusCode, merged)
	}
	if n := scalar(`SELECT count(*)::text FROM audit_events WHERE action = 'proposal.merged' AND detail->>'propuesta' = '3' AND token_id IS NOT NULL AND ip <> ''`); n != "1" {
		t.Errorf("la unión por la API no consta con su token y su dirección: %s", n)
	}
	noRewrite("unida", "3")
	if code, out := api("/3/comments", `{"body":"Gracias."}`); code != 201 {
		t.Errorf("unida, comentar: %d %s", code, out)
	}
	if code, out := patch("3", anaTok, `{"body":"Lo que entra, con una nota."}`); code != 200 {
		t.Errorf("unida, quien mantiene: %d %s", code, out)
	}

	// Si la cierra quien la propuso, no es moderación: comenta y reabre.
	if code, out := api("/2/close", `{}`); code != 200 {
		t.Fatalf("cerrar la propia: %d %s", code, out)
	}
	if code, out := api("/2/comments", `{"body":"la retomo"}`); code != 201 {
		t.Errorf("comentar la que cerró su autor: %d %s", code, out)
	}
	if code, out := api("/2/reopen", `{}`); code != 200 {
		t.Errorf("reabrir la propia: %d %s", code, out)
	}
}
