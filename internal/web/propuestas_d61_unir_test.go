package web_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Editar sin subir versión (D61): lo que se une es el título que se vio, y la edición pasa las mismas puertas que comentar y
// proponer.
func TestPropuestasEditarTituloYUnir(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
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
	ana, beto, carla := user("ana"), user("beto"), user("carla")
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	sql := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	scalar := func(query string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, query, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	sql("UPDATE projects SET visibility = 'public' WHERE id = $1", proj.ID)
	proj.Visibility = "public"

	tk := tokens.New(pool, authz.New(q))
	mint := func(u store.User, perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, tokens.CreateInput{Owner: u, Name: "d61u-" + u.Handle, Permissions: perms})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	betoTok := mint(beto, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)
	anaTok := mint(ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	logins, err := auth.New(pool, q, cfg.BaseURL, false)
	if err != nil {
		t.Fatal(err)
	}
	session := func(u store.User) *env {
		e := &env{srv: srv, h: srv.Handler(), q: q, pl: pool, service: logins}
		e.sessionFor(t, u.ID)
		return e
	}
	webAna, webBeto, webCarla := session(ana), session(beto), session(carla)
	send := func(method, token, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, ts.URL+"/api/v1/projects/equipo/demo/proposals"+path, strings.NewReader(body))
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
	client := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil)
	agent, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(betoTok)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	rewriteMCP := func(args map[string]any) bool {
		t.Helper()
		args["project"], args["proposal"] = "equipo/demo", 1
		res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "propose_change", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return !res.IsError
	}
	const base = "/equipo/demo/propuestas"
	create := func(title, file string) {
		t.Helper()
		if code, out := send("POST", betoTok, "", `{"title":"`+title+`","body":"Texto.","files":[{"path":"`+file+`","content":"x\n"}]}`); code != 201 {
			t.Fatalf("crear: %d %s", code, out)
		}
	}
	state := func(n int) string {
		return scalar(`SELECT title || '|' || state || '|' || rev FROM proposals WHERE project_id = $1 AND number = $2`, proj.ID, n)
	}
	desc := func() string {
		return scalar(`SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'description'`, proj.ID)
	}
	create("Arreglo", "uno.md")

	// Las puertas de comentar: nada cambia (ni menciona) por la API, /mcp ni la web.
	com := community.New(pool, q)
	refused := func(step, code string) {
		t.Helper()
		before := state(1) + desc()
		if got, out := send("PATCH", betoTok, "/1", `{"body":"hola @ana"}`); got != 403 || !strings.Contains(out, code) {
			t.Errorf("%s, PATCH: %d %s", step, got, out)
		}
		if rewriteMCP(map[string]any{"title": "hola @ana"}) {
			t.Errorf("%s: propose_change sin archivos pasó", step)
		}
		webBeto.postForm(t, base+"/1/titulo", url.Values{"titulo": {"hola @ana"}})
		webBeto.postForm(t, base+"/1/descripcion", url.Values{"body": {"hola @ana"}})
		if after := state(1) + desc(); after != before {
			t.Errorf("%s: cambió de %q a %q", step, before, after)
		}
	}
	if _, err := com.SetLimit(ctx, proj, ana, community.LimitMembersOnly, "24h", 0, "oleada de spam"); err != nil {
		t.Fatal(err)
	}
	refused("solo miembros", "interaction_limited")
	if _, err := com.LiftLimit(ctx, proj, ana); err != nil {
		t.Fatal(err)
	}
	policy := func(change func(*community.Policy)) {
		t.Helper()
		pol := community.DefaultPolicy()
		change(&pol)
		if _, err := com.SetPolicy(ctx, proj, ana, pol); err != nil {
			t.Fatal(err)
		}
	}
	policy(func(p *community.Policy) { p.CommentsNonMembers = false })
	refused("comentarios cerrados", "participation_closed")

	// «Exige issue aceptada» también al editar.
	policy(func(p *community.Policy) { p.RequiresAcceptedIssue = true })
	for _, body := range []string{`{"title":"Sin issue"}`, `{"body":"Sin issue."}`} {
		if code, out := send("PATCH", betoTok, "/1", body); code != 422 || !strings.Contains(out, "issue aceptada") {
			t.Errorf("sin issue aceptada, %s: %d %s", body, code, out)
		}
	}
	expect(t, webBeto.postForm(t, base+"/1/descripcion", url.Values{"body": {"Sin issue."}}), http.StatusUnprocessableEntity, "issue aceptada")
	if got := state(1) + desc(); got != "Arreglo|open|1Texto." {
		t.Errorf("sin issue aceptada: %s", got)
	}
	policy(func(*community.Policy) {})

	// Con la aprobación de una zona pendiente, quien no tiene triaje no cambia nada.
	sql(`UPDATE proposals SET pending_approval = 1, pending_by_name = 'ana', pending_at = now() WHERE project_id = $1 AND number = 1`, proj.ID)
	if code, out := send("PATCH", betoTok, "/1", `{"title":"Otro"}`); code != 403 || !strings.Contains(out, "aprobación") {
		t.Errorf("aprobación pendiente: %d %s", code, out)
	}
	webBeto.postForm(t, base+"/1/descripcion", url.Values{"body": {"Otra."}})
	if got := state(1) + desc(); got != "Arreglo|open|1Texto." {
		t.Errorf("aprobación pendiente: %s", got)
	}
	sql(`UPDATE proposals SET pending_approval = NULL, pending_by_name = NULL, pending_at = NULL WHERE project_id = $1 AND number = 1`, proj.ID)

	// Haber escrito la descripción el último no deja seguir editándola.
	sql(`UPDATE conv_comments SET author_id = $2 WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'description'`, proj.ID, carla.ID)
	id := scalar(`SELECT id::text FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '1' AND role = 'description'`, proj.ID)
	webCarla.postForm(t, base+"/1/comentarios/"+id+"/editar", url.Values{"body": {"de carla"}})
	if desc() != "Texto." {
		t.Errorf("la última editora: %s", desc())
	}

	// El título que entra es el que se vio. El de una línea: los saltos no llegan al mensaje del @N.
	if code, out := send("PATCH", betoTok, "/1", `{"title":"Arreglo\n\ncierra   #3"}`); code != 200 {
		t.Fatalf("renombrar: %d %s", code, out)
	}
	if got := state(1); got != "Arreglo cierra #3|open|1" {
		t.Fatalf("en una línea: %q", got)
	}
	for _, body := range []string{`{"version":1}`, `{"version":1,"title":"Arreglo"}`} {
		if code, out := send("POST", anaTok, "/1/merge", body); code != 409 || !strings.Contains(out, "title_changed") {
			t.Errorf("unir %s: %d %s", body, code, out)
		}
	}
	// «Unir» lleva el título: en el formulario, en lo que decide si se repinta y en la confirmación.
	// Quien une desde la web no tiene que mandar ningún campo: el aviso del título no le habla solo de la API.
	expect(t, webAna.get(t, base+"/1"), http.StatusOK, `name="titulo" value="Arreglo cierra #3"`, `data-visto="`+base+`/1#0#Arreglo cierra #3"`, "¿Unir #1 «Arreglo cierra #3» al tronco?", "Revisa el título antes de unir", "La web ya lo manda al unir")
	expect(t, webAna.postSeen(t, base+"/1/unir", url.Values{"version": {"1"}, "titulo": {"Arreglo"}}), http.StatusUnprocessableEntity, "El título cambió")
	if got := state(1); got != "Arreglo cierra #3|open|1" {
		t.Fatalf("no debía unirse: %q", got)
	}
	if code, out := send("POST", anaTok, "/1/merge", `{"version":1,"title":"Arreglo cierra #3"}`); code != 200 {
		t.Fatalf("unir con el título visto: %d %s", code, out)
	}

	// Sin `title` se une si el cambio fue de quien puede unir, o vino con la versión.
	create("Dos", "dos.md")
	if code, out := send("PATCH", anaTok, "/2", `{"title":"Dos, retocado"}`); code != 200 {
		t.Fatalf("retocar: %d %s", code, out)
	}
	if code, out := send("POST", anaTok, "/2/merge", `{"version":1}`); code != 200 {
		t.Errorf("unir tras retocar quien mantiene: %d %s", code, out)
	}
	create("Tres", "tres.md")
	if code, out := send("POST", betoTok, "/3/versions", `{"version":1,"title":"Tres, versión dos","files":[{"path":"tres.md","content":"y\n"}]}`); code != 200 {
		t.Fatalf("versión: %d %s", code, out)
	}
	if code, out := send("POST", anaTok, "/3/merge", `{"version":2}`); code != 200 {
		t.Errorf("unir la versión con título nuevo: %d %s", code, out)
	}

	// Una versión posterior no borra que el título lo puso quien no puede unir: ni tras un PATCH ni tras otra versión.
	version := func(n, body string) {
		t.Helper()
		if code, out := send("POST", betoTok, "/"+n+"/versions", body); code != 200 {
			t.Fatalf("versión de #%s: %d %s", n, code, out)
		}
	}
	unseen := func(n, merge string) {
		t.Helper()
		if code, out := send("POST", anaTok, "/"+n+"/merge", merge); code != 409 || !strings.Contains(out, "title_changed") {
			t.Errorf("unir #%s sin título visto: %d %s", n, code, out)
		}
	}
	create("Cuatro", "cuatro.md")
	if code, out := send("PATCH", betoTok, "/4", `{"title":"Cuatro, otro"}`); code != 200 {
		t.Fatalf("renombrar #4: %d %s", code, out)
	}
	version("4", `{"version":1,"files":[{"path":"cuatro.md","content":"y\n"}]}`)
	unseen("4", `{"version":2}`)
	create("Cinco", "cinco.md")
	version("5", `{"version":1,"title":"Cinco, otro","files":[{"path":"cinco.md","content":"y\n"}]}`)
	version("5", `{"version":2,"files":[{"path":"cinco.md","content":"z\n"}]}`)
	unseen("5", `{"version":3}`)
	if code, out := send("PATCH", anaTok, "/5", `{"title":"Cinco, revisado"}`); code != 200 {
		t.Fatalf("retocar #5: %d %s", code, out)
	}
	if code, out := send("POST", anaTok, "/5/merge", `{"version":3}`); code != 200 {
		t.Errorf("tras retocar quien mantiene: %d %s", code, out)
	}

	// Cambiar título o descripción con una versión también pasa la puerta de comentar: API, /mcp y la web.
	policy(func(p *community.Policy) { p.CommentsNonMembers = false })
	four := func() string {
		return state(4) + scalar(`SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'proposal' AND subject_key = '4' AND role = 'description'`, proj.ID)
	}
	before := four()
	tip := scalar(`SELECT base_tx::text FROM proposals WHERE project_id = $1 AND number = 4`, proj.ID)
	if code, out := send("POST", betoTok, "/4/versions", `{"version":2,"title":"hola @ana","files":[{"path":"cuatro.md","content":"w\n"}]}`); code != 422 || !strings.Contains(out, "Los comentarios de este proyecto") {
		t.Errorf("versión con título y comentarios cerrados: %d %s", code, out)
	}
	res, err := agent.CallTool(ctx, &mcp.CallToolParams{Name: "propose_change", Arguments: map[string]any{"project": "equipo/demo", "proposal": 4, "version": 2, "title": "hola @ana", "base_tx": json.Number(tip), "files": []map[string]any{{"path": "cuatro.md", "content": "w\n"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if why, _ := json.Marshal(res.Content); !res.IsError || !strings.Contains(string(why), "Los comentarios de este proyecto") {
		t.Errorf("propose_change con archivos y título: %s", why)
	}
	webBeto.postForm(t, base+"/4/actualizar", url.Values{"version": {"2"}, "titulo": {"Cuatro, otro"}, "descripcion": {"hola @ana"}, "base": {tip}, "ruta": {"cuatro.md"}, "contenido": {"w\n"}})
	if got := four(); got != before {
		t.Errorf("con comentarios cerrados cambió de %q a %q", before, got)
	}
	version("4", `{"version":2,"files":[{"path":"cuatro.md","content":"w\n"}]}`) // sin tocar el texto sigue subiendo versiones
}
