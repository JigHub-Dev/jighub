package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/terminal"
	"jighub/internal/terminalid"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// pruebasJigd es fakeIncidentes con una clave dentro de cada nombre de prueba, resumen del fallo y salida que da el verificador.
// Lo que no atiende (la portada del proyecto) lo contesta fakeJigd.
func pruebasJigd(t *testing.T, clave string) *jigd.Client {
	t.Helper()
	base, resto := fakeIncidentes(t, time.Now()), fakeJigd(t, t.TempDir())
	ms := func(d time.Duration) int64 { return time.Now().Add(d).UnixMilli() }
	prueba, resumen := "pkg::TestRaro/"+clave, "pánico con "+clave
	pruebas := []string{"pkg::TestRaro", prueba}
	incidente := map[string]any{"id": 3, "reason": "tests_failed", "opened_ms": ms(-10 * time.Minute), "green": 2, "tip": 6, "runs": 1,
		"summary": resumen, "suspects": []int{6, 5}, "tests": pruebas,
		"responsible": map[string]any{"agent": "ana", "folder": "f", "motive": "rompe el cobro", "task": "t", "tx": 6}}
	corrida := map[string]any{"run_id": 3, "scope": "full", "tip": 6, "started_ms": ms(-11 * time.Minute), "finished_ms": ms(-10 * time.Minute), "ok": false,
		"covers": map[string]any{"from": 5, "to": 6}, "counts": map[string]any{"fail": 1, "flaky": 0}, "output": "salida con " + clave + "\n"}
	override := func(op string) (any, bool) {
		switch op {
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 6, "incident": incidente, "running": nil, "unverified": 4, "unfull": 0,
				"green":        map[string]any{"tx": 2, "scope": "full", "time_ms": ms(-2 * time.Hour)},
				"history":      []any{map[string]any{"id": 2, "reason": "tests_failed", "opened_ms": ms(-3 * time.Hour), "closed_ms": ms(-2 * time.Hour), "closed_by": 4, "revert_tx": 4, "green": 2, "suspects": []int{3}, "summary": resumen, "tests": pruebas}},
				"reverts":      []any{map[string]any{"incident_id": 2, "tx": 3, "revert_tx": 4, "kind": "reverted", "agent": "bea", "motive": "cambia el cobro", "summary": resumen, "tests": pruebas, "time_ms": ms(-2 * time.Hour), "recover": "jig reapply @3"}},
				"held":         []any{map[string]any{"tx": 5, "agent": "carla", "tests": pruebas, "said": []string{resumen}, "still_red": true, "green": 2, "time_ms": ms(-5 * time.Minute)}},
				"test_history": []any{map[string]any{"test": prueba, "fails": 3, "flaky_passes": 1, "consecutive": 2, "last_ms": ms(-time.Hour), "unstable": true}},
				"flaky":        []any{map[string]any{"tip": 6, "tests": pruebas, "time_ms": ms(-time.Hour)}},
				"stats":        map[string]any{"runs": 5, "green_runs": 3, "incidents": 2, "reverts": 1, "ms_broken_total": 1},
			}, true
		case "folders":
			return map[string]any{"project": "jig", "tip": 6, "folders": []any{},
				"trunk": map[string]any{"tip": 6, "green": 2, "green_full": 2, "green_scope": "full", "incident": incidente, "unfull": 0, "unverified": 4, "verifying": false}}, true
		case "tests":
			return map[string]any{"project": "jig", "tx": 6, "tip": 6, "position": "after_green", "covered_by": nil, "failed_in": corrida, "reverted_by": nil,
				"counts":   map[string]any{"fail": 1, "flaky": 0, "pass": nil, "skipped": nil},
				"failures": []any{map[string]any{"test": "TestRaro/" + clave, "package": "pkg", "file": "pkg/raro_test.go", "line": 42, "flaky": false}}}, true
		case "runs":
			return map[string]any{"project": "jig", "tip": 6, "kept": 1, "next_before": nil, "runs": []any{corrida}}, true
		}
		return nil, false
	}
	dir, _ := os.MkdirTemp("", "jt")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				resp := map[string]any{"id": req.ID, "ok": true}
				if res, ok := override(req.Op); ok {
					resp["result"] = res
				} else {
					var raw json.RawMessage
					err := base.Call(context.Background(), req.Op, req.Args, &raw)
					if err != nil && strings.Contains(err.Error(), "no conoce la operación") {
						err = resto.Call(context.Background(), req.Op, req.Args, &raw)
					}
					if err != nil {
						e := &jigd.Error{Code: "Unknown", Message: err.Error()}
						errors.As(err, &e)
						resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message}
					} else {
						resp["result"] = raw
					}
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

// Cada salida de jighub, pedida o enviada, lleva tapadas las claves que traigan los nombres de las pruebas y el resumen del
// fallo a quien no es miembro. Una salida nueva es una fila más en `pedidas`, o una entrada más en `enviadas`.
func TestLasSalidasVanTapadas(t *testing.T) {
	const clave = "AKIA" + "Q7RXM2PL9KD4WZTN"
	const marca = "clave tapada"
	ctx := context.Background()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir(), WebhooksAllowPrivate: true, Push: true}
	jd := pruebasJigd(t, clave)
	srv, err := web.New(ctx, cfg, pool, jd)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	duena := e.cookie
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	p.Visibility = "public"
	ana := mustUser(t, e, "ana")
	nora, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"}) // con cuenta y sin ser miembro
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertPrefs(ctx, store.UpsertPrefsParams{UserID: ana.ID, Email: "ana@ejemplo.test", EmailImmediate: true, Digest: "dia"}); err != nil {
		t.Fatal(err)
	}

	token := func(u store.User, perms ...authz.Action) string {
		t.Helper()
		raw, _, err := tokens.New(e.pl, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: u, Name: "salidas", Permissions: append(perms, authz.ProjectRead), ProjectIDs: []uuid.UUID{p.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// ---- lo que se envía: un webhook con todos los eventos, el móvil de ana, el vigilante que ve el incidente y una CI ----
	var mu sync.Mutex
	var entregas strings.Builder
	receptor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		entregas.Write(b)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(receptor.Close)
	hub := notify.New(q, notify.AuthzDirectory{Q: q, A: authz.New(q)}, nil)
	srv.SetVivo(hub, live.NewBus(), nil)
	srv.Webhooks().Inline = true
	expect(t, e.cpost(t, "/equipo/jig/ajustes/webhooks", url.Values{"nombre": {"todo"}, "url": {receptor.URL}, "formato": {"json"}, "alcance": {"todos"}}), 200, "whsec_")
	movil := &fakePush{}
	srv.Push().Sender, srv.Push().Margin = movil, 0
	_, alta := phoneBody(t, map[string][2]string{}, "de-ana", false)
	e.register(t, alta, http.StatusNoContent)
	if err := (&live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}).Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	// Lo que reporta una CI de fuera sobre @6.
	informe, _ := json.Marshal(map[string]any{"name": "ci-" + clave, "state": "failure", "summary": "falló con " + clave, "url": "https://ci.example/x?c=" + clave})
	r := httptest.NewRequest(http.MethodPost, origin+"/api/v1/projects/equipo/jig/changes/6/checks", strings.NewReader(string(informe)))
	r.Header.Set("Authorization", "Bearer "+token(ana, authz.ProjectChecks))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if e.h.ServeHTTP(w, r); w.Code != http.StatusOK && w.Code != http.StatusCreated {
		t.Fatalf("reportar el check: %d %.300s", w.Code, body(w))
	}
	e.flush(t)
	// El incidente mandado a la cola queda escrito en un issue, que lee cualquiera.
	if w := e.cpost(t, "/equipo/jig/incidentes/3/cola", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("mandar a la cola: %d %.300s", w.Code, body(w))
	}
	// Un issue de antes, guardado con el nombre tal cual: se tapa al enseñarlo y lo guardado no se toca.
	guardado := func() (s string) {
		t.Helper()
		if err := e.pl.QueryRow(ctx, `SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = '1' AND role = 'description'`, p.ID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if _, err := e.pl.Exec(ctx, `UPDATE conv_comments SET body = body || $2 WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = '1' AND role = 'description'`,
		p.ID, "\npkg::TestRaro/"+clave+"\n"); err != nil {
		t.Fatal(err)
	}
	antes := guardado()
	var correo strings.Builder
	for _, m := range flushMail(t, e) {
		correo.WriteString(m.subject + "\n" + m.body + "\n")
	}
	enviadas := map[string]string{"webhooks": entregas.String(), "correo": correo.String()}
	for nombre, texto := range enviadas {
		if strings.Contains(texto, clave) {
			t.Errorf("enviada %s: lleva la clave sin tapar: %.600s", nombre, alrededor(texto, clave))
		}
		if !strings.Contains(texto, marca) {
			t.Errorf("enviada %s: no llevó ningún texto de las pruebas, así que no prueba nada: %.300s", nombre, texto)
		}
	}

	// El aviso al móvil no lleva el texto de nada: basta con que salga y no traiga la clave.
	e.flush(t)
	if push := strings.Join(movil.sent, "\n"); push == "" || strings.Contains(push, clave) {
		t.Errorf("enviada push: %q", push)
	}

	// ---- lo que se pide: web, API, MCP y jh ----
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	type quien struct {
		nombre string
		sesion func()
		token  string
	}
	fuera := []quien{
		{"anónimo", func() { e.cookie = nil }, ""},
		{"de fuera", func() { e.sessionFor(t, nora.ID) }, token(nora)},
	}
	pagina := func(ruta string) func(quien) (int, string) {
		return func(x quien) (int, string) {
			x.sesion()
			w := e.get(t, ruta)
			return w.Code, sinRecursos(body(w))
		}
	}
	api := func(ruta string) func(quien) (int, string) {
		return func(x quien) (int, string) {
			r := httptest.NewRequest(http.MethodGet, origin+ruta, nil)
			if x.token != "" {
				r.Header.Set("Authorization", "Bearer "+x.token)
			}
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			return w.Code, body(w)
		}
	}
	herramienta := func(nombre string, args map[string]any) func(quien) (int, string) {
		return func(x quien) (int, string) {
			if x.token == "" { // por MCP no se entra sin token
				return 0, ""
			}
			s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
				&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(x.token)}, DisableStandaloneSSE: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			args["project"] = "equipo/jig"
			res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: nombre, Arguments: args})
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok {
					b.WriteString(tc.Text)
				}
			}
			if res.IsError {
				return http.StatusInternalServerError, b.String()
			}
			return http.StatusOK, b.String()
		}
	}
	// jh, el programa de terminal, con el token de quien mira: entra una vez y corre la orden.
	carpeta := filepath.Join(t.TempDir(), "jh")
	jh := func(args ...string) func(quien) (int, string) {
		return func(x quien) (int, string) {
			if x.token == "" { // jh no entra sin token
				return 0, ""
			}
			var out strings.Builder
			correr := func(entrada string, args ...string) int {
				return terminal.Ejecutar(ctx, terminal.Entorno{Args: args, Entrada: strings.NewReader(entrada), Salida: &out, Errores: &out,
					Var: func(k string) string {
						if k == strings.ToUpper(terminalid.Nombre)+"_CONFIG" {
							return carpeta
						}
						return ""
					},
					Maquina: "portátil de nora", Sistema: "darwin arm64", Transporte: aCasa{e.h}})
			}
			if got := correr(x.token+"\n", "entrar", origin, "--con-token"); got != 0 {
				t.Fatalf("jh entrar: %d %s", got, out.String())
			}
			out.Reset()
			if got := correr("", args...); got != 0 {
				return http.StatusInternalServerError, out.String()
			}
			return http.StatusOK, out.String()
		}
	}
	const P, A = "/equipo/jig", "/api/v1/projects/equipo/jig"
	pedidas := []struct {
		nombre string
		leer   func(quien) (int, string)
		// sinTexto: esa salida puede no traer nada de las pruebas; las demás tienen que traerlo, tapado.
		sinTexto bool
	}{
		{"web: portada del proyecto", pagina(P + "/"), true},
		{"web: incidentes", pagina(P + "/incidentes"), true},
		{"web: incidente", pagina(P + "/incidentes/3"), false},
		{"web: informe del incidente", pagina(P + "/incidentes/3/informe"), false},
		{"web: verificación", pagina(P + "/verificacion"), false},
		{"web: verificación en vivo", pagina(P + "/verificacion/vivo"), false},
		{"web: historia de una prueba", pagina(P + "/verificacion/prueba?nombre=" + url.QueryEscape("pkg::TestRaro")), true},
		{"web: pruebas de una ruta", pagina(P + "/verificacion/ruta?ruta=pkg/raro_test.go"), true},
		{"web: cambio", pagina(P + "/cambio/6"), false},
		{"web: pruebas del cambio", pagina(P + "/cambio/6/pruebas"), false},
		{"web: estadísticas", pagina(P + "/estadisticas"), false},
		{"web: issue del incidente", pagina(P + "/issues/1"), false},
		{"feed de actividad", pagina("/orgs/equipo/actividad.atom"), true},
		{"API: verificación", api(A + "/verification"), false},
		{"API: por qué está rojo", api(A + "/verification/why"), false},
		{"API: por qué se revirtió", api(A + "/verification/why?change=3"), false},
		{"API: incidentes", api(A + "/incidents"), false},
		{"API: un incidente", api(A + "/incidents/3"), false},
		{"API: informe", api(A + "/incidents/3/report"), false},
		{"API: historia de una prueba", api(A + "/verification/test-history?test=" + url.QueryEscape("pkg::TestRaro")), false},
		{"API: inestables", api(A + "/verification/flaky-tests?all=true"), false},
		{"API: pruebas de una ruta", api(A + "/verification/path-failures?path=pkg/raro_test.go"), true},
		{"API: eventos", api(A + "/events"), false},
		{"API: issue del incidente", api(A + "/issues/1"), false},
		{"MCP: why_red", herramienta("why_red", map[string]any{}), false},
		{"MCP: incidents", herramienta("incidents", map[string]any{"id": 3}), false},
		{"MCP: test_history", herramienta("test_history", map[string]any{"test": "pkg::TestRaro"}), true},
		{"MCP: flaky_tests", herramienta("flaky_tests", map[string]any{"all": true}), false},
		{"API: checks", api(A + "/changes/6/checks"), false},
		{"API: historial de un check", api(A + "/changes/6/checks/ci-" + clave + "/history"), false},
		{"API: qué le falta a un cambio", api(A + "/changes/6/missing"), true},
		{"API: por qué se revirtió @6", api(A + "/verification/why?change=6"), false},
		{"MCP: list_checks", herramienta("list_checks", map[string]any{"change": 6}), false},
		{"MCP: check_history", herramienta("check_history", map[string]any{"change": 6, "name": "ci-" + clave}), false},
		{"jh verificacion", jh("verificacion", "equipo/jig"), false},
		{"jh verificacion por-que", jh("verificacion", "por-que", "equipo/jig"), false},
		{"jh verificacion prueba", jh("verificacion", "prueba", "equipo/jig", "pkg::TestRaro"), true},
		{"jh verificacion inestables", jh("verificacion", "inestables", "equipo/jig"), false},
		{"jh verificacion roturas", jh("verificacion", "roturas", "equipo/jig", "pkg/raro_test.go"), true},
		{"jh incidentes", jh("incidentes", "equipo/jig"), true},
		{"jh incidente ver", jh("incidente", "ver", "equipo/jig", "3"), false},
		{"jh incidente informe", jh("incidente", "informe", "equipo/jig", "3"), false},
		{"jh checks", jh("checks", "equipo/jig", "6"), false},
		{"jh issue ver", jh("issue", "ver", "equipo/jig", "1"), false},
		{"jh eventos", jh("eventos", "--proyecto", "equipo/jig"), true},
	}
	for _, salida := range pedidas {
		for _, x := range fuera {
			code, texto := salida.leer(x)
			switch {
			case code == 0:
			case code != http.StatusOK:
				t.Errorf("%s, %s: %d %.300s", salida.nombre, x.nombre, code, texto)
			case strings.Contains(texto, clave):
				t.Errorf("%s, %s: enseña la clave sin tapar: %s", salida.nombre, x.nombre, alrededor(texto, clave))
			case !salida.sinTexto && !strings.Contains(texto, marca):
				t.Errorf("%s, %s: no trae el texto de las pruebas, así que no prueba nada: %.300s", salida.nombre, x.nombre, texto)
			}
		}
	}

	if guardado() != antes {
		t.Error("enseñar el issue tocó lo guardado")
	}

	// A un miembro no le cambia nada, y lo tapado para quien no lo es no se le sirve a él desde la caché.
	e.cookie = duena
	for _, ruta := range []string{P + "/incidentes/3", P + "/verificacion", P + "/cambio/6/pruebas", P + "/cambio/6", P + "/issues/1"} {
		if b := body(e.get(t, ruta)); !strings.Contains(b, clave) {
			t.Errorf("miembro, %s: no lee las pruebas tal cual", ruta)
		}
	}
}

// alrededor es el trozo de texto donde sale s, para decir en qué parte de la salida está.
func alrededor(texto, s string) string {
	i := strings.Index(texto, s)
	if i < 0 {
		return ""
	}
	return texto[max(i-200, 0):min(i+80, len(texto))]
}
