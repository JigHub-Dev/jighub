package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/web"
)

// vivoQueueSlow hace que la cola de fakeVivo lleve más de 10 minutos con el lote en curso y con un land esperando (cola_test.go).
var vivoQueueSlow atomic.Bool

// vivoNota se añade al motivo y a la tarea de A3 (retenidos_claves_web_test.go).
var vivoNota atomic.Value

var vivoCalls struct {
	mu   sync.Mutex
	list []string
}

// fakeVivo es un jigd de juguete con lo «vivo»: un agente trabajando, un incidente abierto, una reversión y una aprobación pendiente.
func fakeVivo(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	rec := func(tx int, agent, motive string) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agent, "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f", "motive": motive, "task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778}
	}
	incident := map[string]any{"id": 2, "reason": "revert_not_clean", "opened_ms": 1797865682778, "green": 1, "tip": 3, "runs": 2, "summary": "pánico en TestRaro", "suspects": []int{3, 2}, "tests": []string{"pkg::TestRaro"},
		"responsible": map[string]any{"agent": "ana", "folder": "f", "motive": "rompe", "task": "t", "tx": 3}}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{
				map[string]any{"folder": "jig-01", "state": "busy", "agent": "ana", "task": "migrar la autenticación", "base_tx": 2, "busy_since_ms": 1797865682778, "last_photo_ms": 1797865682778, "photos": 4, "draft_total": 2, "paths": []string{"src/auth.go", "src/login.go"}},
				map[string]any{"folder": "jig-02", "state": "free", "base_tx": 3, "paths": []string{}},
				// P14: dos subagentes de ana (uno parado desde 1970, otro con foto de ahora), uno suelto cuyo padre ya no está y un nieto.
				map[string]any{"folder": "jig-03", "state": "busy", "agent": "ana/revisor", "parent_folder": "jig-01", "subtask": "revisar el login", "task": "migrar la autenticación", "base_tx": 2, "busy_since_ms": 1797865682778, "last_photo_ms": 1, "photos": 2, "draft_total": 1, "paths": []string{"src/login.go"}},
				map[string]any{"folder": "jig-04", "state": "busy", "agent": "ana/pruebas", "parent_folder": "jig-01", "subtask": "escribir las pruebas", "task": "migrar la autenticación", "base_tx": 2, "busy_since_ms": 1797865682778, "last_photo_ms": time.Now().UnixMilli(), "photos": 3, "draft_total": 0, "paths": []string{}},
				map[string]any{"folder": "jig-05", "state": "busy", "agent": "bea/limpieza", "parent_folder": "jig-09", "subtask": "limpiar dependencias", "task": "tocar pagos", "base_tx": 2, "busy_since_ms": 1797865682778, "last_photo_ms": time.Now().UnixMilli(), "photos": 1, "draft_total": 0, "paths": []string{}},
				map[string]any{"folder": "jig-06", "state": "busy", "agent": "ana/pruebas/lint", "parent_folder": "jig-04", "subtask": "pasar el linter", "task": "migrar la autenticación", "base_tx": 2, "busy_since_ms": 1797865682778, "last_photo_ms": time.Now().UnixMilli(), "photos": 1, "draft_total": 0, "paths": []string{}},
			}, "trunk": map[string]any{"tip": 3, "green": 1, "green_full": 1, "green_scope": "full", "incident": incident, "unfull": 2, "unverified": 2, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 3, "incident": incident, "running": nil, "unverified": 2, "unfull": 2,
				"last_run":     map[string]any{"ok": false, "duration_ms": 61000, "scope": "full", "tip": 3, "time_ms": 1797865682778},
				"green":        map[string]any{"tx": 1, "scope": "full", "time_ms": 1797865682778},
				"reverts":      []any{map[string]any{"tx": 2, "revert_tx": 3, "kind": "reverted", "agent": "ana", "motive": "x", "summary": "falló", "tests": []string{}, "time_ms": 1797865682778, "recover": "jig reapply @2"}},
				"stats":        map[string]any{"runs": 3, "green_runs": 2, "incidents": 1, "reverts": 1, "ms_broken_total": 90000},
				"test_history": []any{map[string]any{"test": "pkg::TestRaro", "fails": 2, "unstable": true, "last_ms": 1797865682778}}}, nil
		case "concerns":
			return map[string]any{"concerns": []any{}}, nil
		case "board":
			return map[string]any{"project": "jig", "folders": []any{map[string]any{"folder": "jig-01", "agent": "ana", "behind": 1, "idle_s": 5, "files": 2, "paths": []string{"src/auth.go"}, "task": "migrar la autenticación", "base_tx": 2}},
				"hot_zones": []any{map[string]any{"zone": "src", "folders": []any{map[string]any{"folder": "jig-01", "agent": "ana", "files": 1}, map[string]any{"folder": "jig-02", "agent": "bea", "files": 1}}}}, "approvals": map[string]any{"pending": 1}, "recent": []any{}}, nil
		case "approvals":
			nota, _ := vivoNota.Load().(string)
			return map[string]any{"project": "jig", "approvals": []any{
				map[string]any{"id": "A3", "agent": "bea", "task": "tocar pagos" + nota, "motive": "cambia el cobro" + nota, "state": "pending", "created_unix_ms": 1797865682778, "files_total": 3,
					"reasons": []any{map[string]any{"kind": "zone", "trigger": "path", "zone": "pagos", "rule": []string{"pagos/**"}, "matched_paths": []string{"pagos/cobro.go"}, "omitted": 0}},
					"paths":   []any{map[string]any{"path": "pagos/cobro.go", "op": "modify", "secret_like": false}}},
				map[string]any{"id": "A2", "agent": "bea", "task": "viejo", "motive": "ya decidido", "state": "landed", "tx": 7, "created_unix_ms": 1797865600000,
					"decision": map[string]any{"by": "ana", "human": "ana", "time": 1797865650000}},
				map[string]any{"id": "A4", "agent": "ana", "task": "mi propio cambio", "motive": "lo hice yo", "state": "pending", "created_unix_ms": 1797865682779,
					"reasons": []any{map[string]any{"kind": "zone", "zone": "pagos", "matched_paths": []string{"pagos/mio.go"}}}},
			}}, nil
		case "approval": // una sola, fresca: es lo que lee la regla antes de decidir
			author := map[any]string{"A3": "bea", "A4": "ana"}[args["id"]]
			if author == "" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			// La fecha es la de la lista, como en jig: sin ella un nombre de carril no se atribuye a ninguna cuenta.
			created := map[any]int{"A3": 1797865682778, "A4": 1797865682779}[args["id"]]
			return map[string]any{"id": args["id"], "agent": author, "state": "pending", "created_unix_ms": created}, nil
		case "approve", "reject":
			vivoCalls.mu.Lock()
			vivoCalls.list = append(vivoCalls.list, op+" "+fmt.Sprint(args["id"])+" by "+fmt.Sprint(args["by"])+" "+fmt.Sprint(args["reason"]))
			vivoCalls.mu.Unlock()
			return map[string]any{"ok": true}, nil
		case "queue":
			elapsed, waited := 1500, 4000
			if vivoQueueSlow.Load() {
				elapsed, waited = 11*60*1000, 12*60*1000
			}
			return map[string]any{"project": "jig", "tip": 3,
				"waiting": []any{map[string]any{"agent": "bea", "folder": "jig-02", "task": "tocar pagos", "since_ms": waited, "files": 3, "zones": []string{}}},
				"running": map[string]any{"batch_id": 9, "started_ms": 1, "elapsed_ms": elapsed, "phase": "check", "members": []any{map[string]any{"agent": "ana", "folder": "jig-01", "task": "migrar la autenticación"}}},
				"recent": []any{
					map[string]any{"batch_id": 8, "started_ms": 1797865682778, "took_ms": 900, "size": 2, "txs": []int{2, 3}, "outcome": "entered", "members": []any{
						map[string]any{"agent": "ana", "task": "migrar la autenticación", "outcome": "entered", "tx": 3}, map[string]any{"agent": "bea", "task": "tocar pagos", "outcome": "conflict"}}},
					map[string]any{"batch_id": 7, "started_ms": 1797865600000, "took_ms": 100, "size": 1, "txs": []int{1}, "outcome": "entered", "members": []any{
						map[string]any{"agent": "ana", "task": "primero", "outcome": "entered", "tx": 1}}},
					map[string]any{"batch_id": 6, "started_ms": 1797865500000, "took_ms": 3000, "size": 1, "txs": []int{}, "outcome": "check_failed", "members": []any{
						map[string]any{"agent": "cris", "task": "romper la compilación", "outcome": "check_failed"}}}}}, nil
		case "runs":
			return map[string]any{"project": "jig", "tip": 3, "kept": 2, "next_before": 1, "runs": []any{
				map[string]any{"run_id": 2, "scope": "affected", "tip": 3, "started_ms": 1797865600000, "finished_ms": 1797865661000, "ok": false, "covers": map[string]any{"from": 2, "to": 3}, "counts": map[string]any{"fail": 2, "flaky": 1}},
				map[string]any{"run_id": 1, "scope": "full", "tip": 1, "started_ms": 1797865500000, "finished_ms": 1797865560000, "ok": true, "covers": map[string]any{"from": 1, "to": 1}, "counts": map[string]any{"fail": 0, "flaky": 0}}}}, nil
		case "tests":
			return map[string]any{"project": "jig", "tx": args["tx"], "tip": 3, "position": "after_green", "covered_by": nil, "failed_in": map[string]any{"run_id": 2, "scope": "affected", "tip": 3, "receipt": "1797865661000-verify.json"}, "reverted_by": nil,
				"counts":   map[string]any{"fail": 1, "flaky": 0, "pass": nil, "skipped": nil},
				"failures": []any{map[string]any{"test": "TestRaro", "package": "pkg", "file": "pkg/raro_test.go", "line": 42, "flaky": false}}}, nil
		case "approval_policy":
			return map[string]any{"project": "jig", "enabled": true, "zones": []any{map[string]any{"name": "pagos", "paths": []string{"pagos/**"}}}, "sensitive_commands": []string{}, "source": map[string]any{"file": "jig.toml", "tx": 3}}, nil
		case "log":
			return map[string]any{"project": "jig", "tip": 3, "records": []any{rec(3, "ana", "rompe"), rec(2, "ana", "antes"), rec(1, "ana", "primero")}}, nil
		case "show":
			saw := map[string]any{}
			if tx, _ := args["tx"].(float64); tx == 3 {
				saw = map[string]any{"batch_id": 8, "batch_size": 2} // entró en el lote 8 de la cola (cola_test.go)
			}
			return map[string]any{"tx": args["tx"], "agent": "ana", "kind": map[string]any{"type": "land"}, "links": map[string]any{"in": []any{map[string]any{"kind": "fixes", "tx": 9}}, "out": []any{}}, "agent_says": map[string]any{}, "server_saw": saw, "changes": []any{}}, nil
		}
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	}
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
				res, e := handler(req.Op, req.Args)
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message}
				} else {
					resp["ok"], resp["result"] = true, res
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func newVivoEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	return &env{h: srv.Handler(), service: svc, q: q, pl: pool}
}

func TestSwarmMemberSeesFoldersAnonymousOnlyCount(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/enjambre"))
	for _, want := range []string{"migrar la autenticación", "jig-01", "src/auth.go", "Cola de land", "Ver la cola", "compilando ahora", "esperando", "Zonas calientes", "5 agentes trabajando"} {
		if !strings.Contains(b, want) {
			t.Errorf("enjambre de miembro: falta %q", want)
		}
	}
	// El mismo proyecto, público, visto sin sesión.
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	w := e.get(t, "/equipo/jig/enjambre")
	b = body(w)
	if w.Code != 200 || !strings.Contains(b, "agentes trabajando ahora") {
		t.Fatalf("el anónimo debe ver cuántos trabajan: %d", w.Code)
	}
	for _, leak := range []string{"migrar la autenticación", "jig-01", "src/auth.go", "ana/revisor", "revisar el login", "subagente"} {
		if strings.Contains(b, leak) {
			t.Errorf("el anónimo no debe ver %q", leak)
		}
	}
	for _, ruta := range []string{"/aprobaciones", "/aprobaciones/vivo", "/aprobaciones/historial", "/enjambre/vivo"} {
		b := sinRecursos(body(e.get(t, "/equipo/jig"+ruta)))
		for _, leak := range []string{"A3", "tocar pagos", "cambia el cobro", "migrar la autenticación"} {
			if strings.Contains(b, leak) {
				t.Errorf("el anónimo no ve la cola de aprobaciones: %q en %s", leak, ruta)
			}
		}
	}
}

// El Enjambre muestra el árbol de P14: los subagentes cuelgan de la carpeta de su padre, con subtarea, estado y aviso de parada.
func TestSwarmShowsSubagentTree(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/enjambre"))
	for _, want := range []string{
		"ana/revisor", "revisar el login", "ana/pruebas", "escribir las pruebas", "ana/pruebas/lint", "pasar el linter",
		"3 subagentes",       // ana: revisor, pruebas y el linter de pruebas
		"1 subagente parado", // el revisor lleva mucho sin foto
		"subagente suelto", "bea/limpieza", "que ya no está ocupada", "Subtarea: limpiar dependencias",
		"Subagentes</dt>",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("árbol de subagentes: falta %q", want)
		}
	}
	// Los hijos van dentro de la tarjeta de ana, no como tarjetas aparte: 2 tarjetas raíz (ana y el suelto), no 5.
	if n := strings.Count(b, `<article class="tarjeta`); n != 2 {
		t.Errorf("tarjetas raíz: %d, quiero 2", n)
	}
	if n := strings.Count(b, `<li class="hijo`); n != 3 {
		t.Errorf("filas de subagente: %d, quiero 3 (revisor, pruebas y el linter anidado en pruebas)", n)
	}
	// Ana espera a un hijo activo: no se marca parada; el hijo parado sí.
	if strings.Contains(b, "<span>parada</span>") {
		t.Error("un padre con subagentes activos no debe salir parado")
	}
	if !strings.Contains(b, "<span>parado</span>") {
		t.Error("el subagente sin fotos debe salir parado")
	}
	// El fragmento que sondea la pantalla lleva el mismo árbol.
	if f := body(e.get(t, "/equipo/jig/enjambre/vivo")); !strings.Contains(f, "ana/pruebas/lint") {
		t.Error("el fragmento vivo no trae el árbol")
	}
}

func TestVerificationShowsIncidentChainAndClaim(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/verificacion"))
	for _, want := range []string{"cubre @2..@3", "2 fallos", "Corridas anteriores", "antes=1", "pkg/raro_test.go:42", "El tronco está roto desde hace", "Qué hacer:", "pánico en TestRaro", "culpable más probable", "@2 → revertido por @3 → arreglado por @9", "inestable", "Tomar el incidente"} {
		if !strings.Contains(b, want) {
			t.Errorf("verificación: falta %q", want)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/verificacion/incidente/2/tomar", nil)
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("tomar el incidente: %d %s", w.Code, w.Body.String())
	}
	if b := body(e.get(t, "/equipo/jig/verificacion")); !strings.Contains(b, "lo lleva Ana") || strings.Contains(b, "Tomar el incidente") {
		t.Error("el incidente tomado debe mostrar a su dueño")
	}
}

// La historia de una prueba: se llega desde Verificación y junta corridas, cuentas y el incidente abierto.
func TestPaginaDeUnaPrueba(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	mustContain(t, "enlace", body(e.get(t, "/equipo/jig/verificacion")), "/equipo/jig/verificacion/prueba?nombre=pkg%3A%3ATestRaro")
	b := body(e.get(t, "/equipo/jig/verificacion/prueba?nombre=pkg%3A%3ATestRaro"))
	mustContain(t, "historia", b, "pkg::TestRaro", "falla ahora", "pkg/raro_test.go:42", "1 de 1 la vieron", "Incidente #2", "Tomar el incidente", "Lo que jig no deja saber")
	mustContain(t, "sin datos", body(e.get(t, "/equipo/jig/verificacion/prueba?nombre=TestNada")), "sin datos")
	if w := e.get(t, "/equipo/jig/verificacion/prueba"); w.Code != http.StatusNotFound {
		t.Errorf("sin nombre: %d", w.Code)
	}
}

// Las roturas por archivo: el formulario sin ruta y, con una, las pruebas de los cambios que la tocaron.
func TestPaginaDePruebasRotasPorArchivo(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	mustContain(t, "formulario", body(e.get(t, "/equipo/jig/verificacion/ruta")), "Archivo o carpeta", "jig no dice qué pruebas cubren un archivo")
	mustContain(t, "sin roturas de la ruta", body(e.get(t, "/equipo/jig/verificacion/ruta?ruta=nada")), "Ninguna de las 1 roturas atribuidas")
	if w := e.get(t, "/equipo/jig/verificacion/ruta?ruta=../x"); w.Code != http.StatusNotFound {
		t.Errorf("ruta inválida: %d", w.Code)
	}
}

func post(t *testing.T, e *env, path, form string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestApprovalsQueueAndDecisionRules(t *testing.T) {
	vivoCalls.mu.Lock()
	vivoCalls.list = nil
	vivoCalls.mu.Unlock()
	e := newVivoEnv(t)
	e.login(t) // «ana»: dueña
	cuentasDeAntes(t, e)
	b := body(e.get(t, "/equipo/jig/aprobaciones"))
	for _, want := range []string{"A3", "tocar pagos", "pagos", "pagos/cobro.go", ">Aprobar<", ">Rechazar<", "pendiente", "Política de aprobación", "pagos/**", "aprobada, entró como @7", "por ana"} {
		if !strings.Contains(b, want) {
			t.Errorf("aprobaciones: falta %q", want)
		}
	}
	// No se ofrece `jig approve`: ya no se emiten tokens con ese permiso.
	if strings.Contains(b, "jig approve") {
		t.Error("ofrece jig approve, que no funciona")
	}
	// A4 es de «ana», que mira: no puede decidirla ni por la web, y se le dice qué hacer.
	if !strings.Contains(b, "invita a alguien como mantenedor") {
		t.Error("lo propio no dice cómo desatascarse")
	}
	if !strings.Contains(b, "no puedes aprobarla") || !strings.Contains(b, "/aprobaciones/A4/retirar") || strings.Contains(b, "/aprobaciones/A3/retirar") {
		t.Error("el autor retira lo suyo y solo lo suyo")
	}
	if w := post(t, e, "/equipo/jig/aprobaciones/A4/aprobar", ""); w.Code != http.StatusForbidden {
		t.Fatalf("aprobar lo propio debe dar 403: %d", w.Code)
	}
	if w := post(t, e, "/equipo/jig/aprobaciones/A3/rechazar", "motivo="); w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=motivo") {
		t.Fatalf("rechazar sin motivo: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := post(t, e, "/equipo/jig/aprobaciones/A3/aprobar", ""); w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=aprobada") {
		t.Fatalf("aprobar: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := post(t, e, "/equipo/jig/aprobaciones/A3/rechazar", "motivo=toca+pagos+sin+prueba"); w.Code != http.StatusSeeOther {
		t.Fatalf("rechazar: %d", w.Code)
	}
	vivoCalls.mu.Lock()
	got := strings.Join(vivoCalls.list, "|")
	vivoCalls.mu.Unlock()
	if got != "approve A3 by ana <nil>|reject A3 by ana toca pagos sin prueba" {
		t.Fatalf("lo que jighub mandó a jigd: %q", got)
	}
}

func TestAvisosListaYMarcaHecho(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	u, _ := e.q.GetUserByHandle(ctx, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	n, err := e.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u.ID, ProjectID: &p.ID, Kind: "version-nueva", Urgency: "inmediata", Subject: "v2",
		Title: "Versión v2 de jig", Body: "toca pagos", Href: "/equipo/jig/versiones", Detail: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	b := body(e.get(t, "/avisos"))
	for _, want := range []string{"Versión v2 de jig", "Versión nueva", "toca pagos", "data-bandeja"} {
		if !strings.Contains(b, want) {
			t.Errorf("avisos: falta %q", want)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/avisos/a"+strings.TrimSpace(itoa(n.ID))+"/hecho", nil)
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("hecho: %d", w.Code)
	}
	if b := body(e.get(t, "/avisos")); strings.Contains(b, "Versión v2 de jig") || !strings.Contains(b, "No hay avisos") {
		t.Error("lo hecho sale de la bandeja")
	}
	expect(t, e.get(t, "/"), 200, `href="/avisos"`) // Avisos sigue a mano desde Inicio
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestEventsSSEReplaysFromCursorWithoutDetails(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q}
	e.login(t)
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	srv.SetVivo(hub, bus, nil)
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, _ := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	for i, k := range []string{"a", "b"} {
		if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: uint64(i + 1), Actor: "ana", Title: "secreto " + k, Key: "land:" + k}); err != nil {
			t.Fatal(err)
		}
	}
	rctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/eventos", nil).WithContext(rctx)
	r.Header.Set("Last-Event-ID", "1")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	b := w.Body.String()
	if !strings.Contains(b, "text/event-stream") && w.Header().Get("Content-Type") != "text/event-stream; charset=utf-8" {
		t.Fatalf("no es SSE: %q", w.Header().Get("Content-Type"))
	}
	if strings.Contains(b, "id: 1\n") || !strings.Contains(b, "id: 2\n") || !strings.Contains(b, `"tipo":"land"`) {
		t.Fatalf("debe reenviar solo lo posterior al cursor:\n%s", b)
	}
	if strings.Contains(b, "secreto") {
		t.Fatal("el flujo no lleva títulos ni cuerpos")
	}
}

// Lo que solo anota el feed no se anuncia ni gasta el tope de 200 del replay: el land que viene detrás sale igual.
func TestElReplayNoGastaSuTopeEnLoDelFeed(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q}
	e.login(t)
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	srv.SetVivo(hub, bus, nil)
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, _ := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 1, Actor: "ana", Title: "a", Key: "land:tope1"}); err != nil {
		t.Fatal(err)
	}
	for i := range 201 {
		if _, err := q.InsertHubEvent(ctx, store.InsertHubEventParams{ProjectID: &p.ID, Kind: "issue.opened", Title: "x", Data: []byte("{}"),
			DedupeKey: "feed:tope" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 2, Actor: "ana", Title: "b", Key: "land:tope2"}); err != nil {
		t.Fatal(err)
	}
	rctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/eventos?cursor=1", nil).WithContext(rctx)
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if b := w.Body.String(); !strings.Contains(b, `"tx":2`) || strings.Contains(b, "issue.opened") {
		t.Fatalf("el land de después sale y lo del feed no:\n%s", b)
	}
}

func TestAvisosSettingsSaveAndShow(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	// La dirección verificada de la cuenta rige sin confirmar (las demás: avisos_correo_test.go).
	ana, err := e.q.GetUserByHandle(context.Background(), "ana")
	if err != nil {
		t.Fatal(err)
	}
	account := "ana@ejemplo.test"
	if err := e.q.SetUserEmail(context.Background(), store.SetUserEmailParams{ID: ana.ID, Email: &account}); err != nil {
		t.Fatal(err)
	}
	form := strings.NewReader("email=ana%40ejemplo.test&inmediato=on&resumen=hora&silenciar=bot-ruidoso")
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/ajustes/avisos", form)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	r.AddCookie(e.cookie)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("guardar: %d %s", w.Code, w.Body.String())
	}
	b := body(e.get(t, "/ajustes/avisos"))
	for _, want := range []string{`value="ana@ejemplo.test"`, "bot-ruidoso", "Avisos"} {
		if !strings.Contains(b, want) {
			t.Errorf("avisos: falta %q", want)
		}
	}
}

func TestChangeTestsTab(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/cambio/3/pruebas")
	b := body(w)
	for _, want := range []string{"Cómo lo cubrió el verificador", "una corrida que falló lo juzgó", "2 · ", "TestRaro", "pkg/raro_test.go:42", "no se sabe", "no hay una lista completa por prueba"} {
		if !strings.Contains(b, want) {
			t.Errorf("pestaña Pruebas: falta %q", want)
		}
	}
	if w.Code != 200 {
		t.Fatalf("código %d", w.Code)
	}
}

// recursos son las direcciones con huella y el nonce de la CSP: cadenas aleatorias que pueden contener «A3» por casualidad.
var recursos = regexp.MustCompile(`/static/[\w./-]+|nonce="[^"]*"`)

func sinRecursos(html string) string { return recursos.ReplaceAllString(html, "") }

// El flujo en vivo no anuncia aprobaciones pendientes a quien no tiene cuenta (COMUNIDAD §7).
func TestEventsSSEHidesApprovalsFromAnonymous(t *testing.T) {
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeVivo(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	srv.SetVivo(hub, bus, nil)
	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, _ := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	for _, ev := range []notify.Event{
		{Project: p, Kind: notify.KindLand, Tx: 1, Actor: "ana", Title: "a", Key: "land:anon"},
		{Project: p, Kind: notify.KindApproval, Subject: "A3", Actor: "bea", Title: "A3", Key: "ap:anon"},
		{Project: p, Kind: notify.KindLand, Tx: 2, Actor: "ana", Title: "b", Key: "land:anon2"},
	} {
		if _, err := hub.Publish(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	rctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/eventos?cursor=1", nil).WithContext(rctx)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if b := w.Body.String(); strings.Contains(b, "aprobacion") || !strings.Contains(b, `"tipo":"land"`) {
		t.Fatalf("un anónimo no recibe la aprobación y sí los lands:\n%s", b)
	}
}
