package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// fakeIncidentes es un jigd de juguete con tres incidentes: el #3 abierto (con sospechosos y culpable), el #2 cerrado por una
// reversión (@3 revertido con @4, arreglado por @9) y el #1 cerrado sin hora de cierre ni reversión.
func fakeIncidentes(t *testing.T, base time.Time) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ms := func(d time.Duration) int64 { return base.Add(d).UnixMilli() }
	rec := func(tx int, agent, motive string) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agent, "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f", "motive": motive, "task": "t", "links": 0, "has_notes": false, "time_unix_ms": ms(-time.Hour)}
	}
	// El #2 se abrió hace 3 h y duró 25 min; el #3 se abrió hace 10 min.
	open2, close2 := -3*time.Hour, -3*time.Hour+25*time.Minute
	incident := map[string]any{"id": 3, "reason": "tests_failed", "opened_ms": ms(-10 * time.Minute), "green": 2, "tip": 6, "runs": 1, "summary": "pánico en TestRaro", "suspects": []int{6, 5}, "tests": []string{"pkg::TestRaro"},
		"responsible": map[string]any{"agent": "ana", "folder": "f", "motive": "rompe el cobro", "task": "t", "tx": 6}}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": 6, "folders": []any{}, "trunk": map[string]any{"tip": 6, "green": 2, "green_full": 2, "green_scope": "full", "incident": incident, "unfull": 0, "unverified": 4, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 6, "incident": incident, "running": nil, "unverified": 4, "unfull": 0,
				"green": map[string]any{"tx": 2, "scope": "full", "time_ms": ms(-2 * time.Hour)},
				"history": []any{
					map[string]any{"id": 2, "reason": "tests_failed", "opened_ms": ms(open2), "closed_ms": ms(close2), "closed_by": 4, "revert_tx": 4, "green": 2, "suspects": []int{3}, "summary": "falló TestCobro", "tests": []string{"pkg::TestCobro"},
						"responsible": map[string]any{"agent": "bea", "folder": "f", "motive": "cambia el cobro", "task": "t", "tx": 3}},
					map[string]any{"id": 1, "reason": "no_baseline", "opened_ms": ms(-30 * time.Hour), "closed_ms": 0, "closed_by": nil},
				},
				"held":    []any{map[string]any{"tx": 5, "agent": "carla", "tests": []string{"pkg::TestDuda"}, "said": []string{"nadie más puede confirmar el árbol con el cambio"}, "still_red": true, "green": 2, "time_ms": ms(-5 * time.Minute)}},
				"reverts": []any{map[string]any{"incident_id": 2, "tx": 3, "revert_tx": 4, "kind": "reverted", "agent": "bea", "motive": "cambia el cobro", "summary": "falló TestCobro", "tests": []string{"pkg::TestCobro"}, "time_ms": ms(close2 - time.Minute), "recover": "jig reapply @3"}},
				"stats":   map[string]any{"runs": 5, "green_runs": 3, "incidents": 3, "reverts": 1, "ms_broken_total": 1},
			}, nil
		case "runs":
			if args["before"] == float64(99) { // para probar que no poder leerlas no es «no hay»
				return nil, &jigd.Error{Code: "Internal", Message: "sin corridas"}
			}
			return map[string]any{"project": "jig", "tip": 6, "kept": 3, "next_before": nil, "runs": []any{
				map[string]any{"run_id": 3, "scope": "full", "tip": 6, "started_ms": ms(-11 * time.Minute), "finished_ms": ms(-10 * time.Minute), "ok": false, "covers": map[string]any{"from": 5, "to": 6}, "counts": map[string]any{"fail": 1, "flaky": 0}},
				map[string]any{"run_id": 2, "scope": "full", "tip": 4, "started_ms": ms(close2 - 2*time.Minute), "finished_ms": ms(close2), "ok": true, "covers": map[string]any{"from": 4, "to": 4}, "counts": map[string]any{"fail": 0, "flaky": 0}},
				map[string]any{"run_id": 1, "scope": "affected", "tip": 3, "started_ms": ms(open2 - 2*time.Minute), "finished_ms": ms(open2), "ok": false, "covers": map[string]any{"from": 3, "to": 3}, "counts": map[string]any{"fail": 2, "flaky": 1}},
			}}, nil
		case "tests":
			if args["tx"] == float64(3) {
				return map[string]any{"project": "jig", "tx": 3, "tip": 6, "position": "reverted", "covered_by": nil, "failed_in": map[string]any{"run_id": 1, "scope": "affected", "tip": 3}, "reverted_by": 4,
					"counts":   map[string]any{"fail": 2, "flaky": 1, "pass": nil, "skipped": nil},
					"failures": []any{map[string]any{"test": "TestCobro", "package": "pkg", "file": "pkg/cobro_test.go", "line": 12, "flaky": false}}}, nil
			}
			return map[string]any{"project": "jig", "tx": args["tx"], "tip": 6, "position": "after_green", "covered_by": nil, "failed_in": map[string]any{"run_id": 3, "scope": "full", "tip": 6}, "reverted_by": nil,
				"counts":   map[string]any{"fail": 1, "flaky": 0, "pass": nil, "skipped": nil},
				"failures": []any{map[string]any{"test": "TestRaro", "package": "pkg", "file": "pkg/raro_test.go", "line": 42, "flaky": false}}}, nil
		case "log":
			var rs []any
			for tx := 6; tx >= 1; tx-- {
				rs = append(rs, rec(tx, "ana", "cambio "+string(rune('0'+tx))))
			}
			return map[string]any{"project": "jig", "tip": 6, "records": rs}, nil
		case "show":
			return map[string]any{"tx": args["tx"], "agent": "ana", "kind": map[string]any{"type": "land"}, "links": map[string]any{"in": []any{map[string]any{"kind": "fixes", "tx": 9}}, "out": []any{}}, "agent_says": map[string]any{}, "server_saw": map[string]any{}, "changes": []any{}}, nil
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
	return jigd.New(filepath.Join(dir, "s"))
}

func newIncidentesEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeIncidentes(t, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
}

func TestIncidentListShowsOpenClosedAndRecovery(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/incidentes")
	if w.Code != 200 {
		t.Fatalf("lista: %d", w.Code)
	}
	b := body(w)
	mustContain(t, "lista de incidentes", b,
		"/equipo/jig/incidentes/3", "/equipo/jig/incidentes/2", "/equipo/jig/incidentes/1",
		"abierto", "cerrado", "Tiempo medio de recuperación", "25 min", // solo el #2 se cerró con hora
		"@3 → ", "sin señalar", "sin dueño", "sin dato",
		"Con reversión", "las pruebas fallaron",
	)
	// Orden: del más reciente al más antiguo.
	i3, i2, i1 := strings.Index(b, "/incidentes/3\""), strings.Index(b, "/incidentes/2\""), strings.Index(b, "/incidentes/1\"")
	if !(i3 >= 0 && i3 < i2 && i2 < i1) {
		t.Errorf("orden de filas: #3 en %d, #2 en %d, #1 en %d", i3, i2, i1)
	}
	// La pestaña del proyecto y el fragmento vivo.
	mustContain(t, "navegación", b, `href="/equipo/jig/incidentes"`)
	if f := body(e.get(t, "/equipo/jig/incidentes/vivo")); !strings.Contains(f, `id="incidentes-vivo"`) {
		t.Error("el fragmento vivo no trae el contenedor")
	}
	// Verificación enlaza con los incidentes y con cada uno.
	v := body(e.get(t, "/equipo/jig/verificacion"))
	mustContain(t, "verificación", v, `href="/equipo/jig/incidentes"`, `href="/equipo/jig/incidentes/3"`, `href="/equipo/jig/incidentes/2"`)
}

// Con un solo runner jig no revierte: lo retenido se ve, con qué hacer, y la franja lo avisa.
func TestRetenidoSeEnsena(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	mustContain(t, "retenido", body(e.get(t, "/equipo/jig/verificacion")),
		"Reversiones retenidas", "carla", "pkg::TestDuda", "nadie más puede confirmar", "segundo runner", "@5, y una rotura nueva",
		`href="/equipo/jig/cambio/5/revertir"`, "jig revert @5", "jig verify --dismiss @5", "1 cambio sin revertir",
	)
	// El alcance del verde se dice en español, como el de cada corrida.
	mustContain(t, "alcance del verde", body(e.get(t, "/equipo/jig/verificacion")), "<small>completa · ")
	// Su página no lo da por «sin probar»: las pruebas corrieron y fallaron.
	mustContain(t, "cambio retenido en rojo", body(e.get(t, "/equipo/jig/cambio/5")), "en rojo", "el servidor no lo revierte solo")
}

func TestIncidentDetailClosedTimeline(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/incidentes/2")
	if w.Code != 200 {
		t.Fatalf("detalle: %d", w.Code)
	}
	b := body(w)
	mustContain(t, "incidente cerrado", b,
		"Línea de tiempo", "Se abrió el incidente", "Corrida en rojo sobre @3", "Revertido @3 con @4", "Se cerró con @4", "Arreglado por @9",
		"Estuvo roto 25 min", "pkg/cobro_test.go:12", "Fallos de @3", "culpable", "cambia el cobro",
		"Sospechosos, del más probable al menos", "Notas de postmortem",
	)
	// Orden de la línea de tiempo: apertura, corrida roja, reversión, cierre y, al final, el arreglo (su hora no se conoce).
	var last int
	for _, s := range []string{"Se abrió el incidente", "Corrida en rojo sobre @3", "Revertido @3 con @4", "Se cerró con @4", "Arreglado por @9"} {
		i := strings.Index(b, s)
		if i < last {
			t.Errorf("la línea de tiempo no va en orden: %q en %d, antes del anterior (%d)", s, i, last)
		}
		last = i
	}
	// Un cerrado no ofrece tomarlo.
	if strings.Contains(b, "Tomar el incidente") {
		t.Error("un incidente cerrado no se toma")
	}
}

func TestIncidentDetailOpenAndClaim(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	b := body(e.get(t, "/equipo/jig/incidentes/3"))
	mustContain(t, "incidente abierto", b,
		"Sigue abierto desde hace", "pánico en TestRaro", "Sospechosos, del más probable al menos", "@6", "@5",
		"pkg/raro_test.go:42", "Fallos de @6", "Tomar el incidente", "sin dueño", "El servidor señala 2 sospechosos", "rompe el cobro",
	)
	// «Ana» ya sale en el menú de la sesión: se cuenta cuántas veces para saber que el dueño se suma.
	anaAntes, anaListaAntes := strings.Count(b, "Ana"), strings.Count(body(e.get(t, "/equipo/jig/incidentes")), "Ana")
	w := post(t, e, "/equipo/jig/verificacion/incidente/3/tomar", "volver=incidente")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/incidentes/3" {
		t.Fatalf("tomar desde la página del incidente: %d %q", w.Code, w.Header().Get("Location"))
	}
	b = body(e.get(t, "/equipo/jig/incidentes/3"))
	if strings.Count(b, "Ana") <= anaAntes || strings.Contains(b, "Tomar el incidente") {
		t.Error("el incidente tomado debe mostrar a su dueño y no ofrecer tomarlo otra vez")
	}
	// Desde Verificación se vuelve a Verificación.
	if w := post(t, e, "/equipo/jig/verificacion/incidente/3/tomar", ""); w.Header().Get("Location") != "/equipo/jig/verificacion" {
		t.Errorf("sin «volver», tomar vuelve a Verificación: %q", w.Header().Get("Location"))
	}
	if l := body(e.get(t, "/equipo/jig/incidentes")); strings.Count(l, "Ana") <= anaListaAntes {
		t.Error("la lista muestra quién lleva el incidente")
	}
}

func TestIncidentUnknownIsNotFound(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	for _, path := range []string{"/equipo/jig/incidentes/99", "/equipo/jig/incidentes/abc", "/equipo/jig/incidentes/0"} {
		if w := e.get(t, path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, quiero 404", path, w.Code)
		}
	}
	if w := post(t, e, "/equipo/jig/incidentes/99/notas", "nota=hola"); w.Code != http.StatusNotFound {
		t.Errorf("nota a un incidente que jig no conoce: %d, quiero 404", w.Code)
	}
	if w := post(t, e, "/equipo/jig/verificacion/incidente/99/tomar", ""); w.Code != http.StatusNotFound {
		t.Errorf("tomar un incidente que jig no conoce: %d, quiero 404", w.Code)
	}
	var n int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM incident_owners`).Scan(&n); err != nil || n != 0 {
		t.Errorf("dueños guardados: %d (%v), quiero 0", n, err)
	}
}

func TestIncidentNotesAppendOnlyWithAuthorAndTime(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	w := post(t, e, "/equipo/jig/incidentes/2/notas", "nota="+urlEnc("## Causa\n\nFalta una prueba de **cobro**."))
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/equipo/jig/incidentes/2#nota-") {
		t.Fatalf("guardar nota: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := post(t, e, "/equipo/jig/incidentes/2/notas", "nota="+urlEnc("Corrección: era el cobro mensual.")); w.Code != http.StatusSeeOther {
		t.Fatalf("segunda nota: %d", w.Code)
	}
	b := body(e.get(t, "/equipo/jig/incidentes/2"))
	mustContain(t, "notas", b, "<strong>cobro</strong>", "Causa", "Corrección: era el cobro mensual.", "<b>Ana</b>", "@ana", "no se edita", `id="nota-`)
	if strings.Index(b, "Falta una prueba") > strings.Index(b, "Corrección: era") {
		t.Error("las notas van de la más antigua a la más reciente")
	}
	// No hay forma de editar ni borrar: la página no ofrece esos controles.
	for _, no := range []string{"Editar nota", "Borrar nota", "Eliminar nota"} {
		if strings.Contains(b, no) {
			t.Errorf("las notas no se editan ni se borran, pero sale %q", no)
		}
	}
	if l := body(e.get(t, "/equipo/jig/incidentes")); !strings.Contains(l, "2 notas") {
		t.Error("la lista cuenta las notas de cada incidente")
	}
	// El HTML de una nota se sanea: un script no llega a la página.
	post(t, e, "/equipo/jig/incidentes/2/notas", "nota="+urlEnc("<script>alert(1)</script> fin"))
	if b := body(e.get(t, "/equipo/jig/incidentes/2")); strings.Contains(b, "<script>alert(1)</script>") {
		t.Error("una nota no puede traer un script")
	}
	var n int
	if err := e.pl.QueryRow(context.Background(), `SELECT count(*) FROM incident_notes`).Scan(&n); err != nil || n != 3 {
		t.Errorf("notas guardadas: %d (%v), quiero 3", n, err)
	}
}

func TestIncidentNoteValidation(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	w := post(t, e, "/equipo/jig/incidentes/2/notas", "nota=+++")
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(body(w), "Escribe la nota antes de guardarla") {
		t.Errorf("nota vacía: %d", w.Code)
	}
	w = post(t, e, "/equipo/jig/incidentes/2/notas", "nota="+strings.Repeat("a", 20001))
	b := body(w)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "pasa de 20000 caracteres") {
		t.Errorf("nota demasiado larga: %d", w.Code)
	}
	// El borrador no se pierde: vuelve en el campo.
	if !strings.Contains(b, strings.Repeat("a", 200)) {
		t.Error("el texto escrito debe volver en el formulario")
	}
	var n int
	_ = e.pl.QueryRow(context.Background(), `SELECT count(*) FROM incident_notes`).Scan(&n)
	if n != 0 {
		t.Errorf("una nota inválida no se guarda: %d", n)
	}
}

func TestIncidentNotesPermissions(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	ctx := context.Background()
	post(t, e, "/equipo/jig/incidentes/2/notas", "nota=secreto+del+postmortem")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}

	// Un lector de la organización lee las notas pero no puede escribir.
	lector, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "lola", DisplayName: "Lola"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: lector.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, lector.ID)
	b := body(e.get(t, "/equipo/jig/incidentes/2"))
	mustContain(t, "lector", b, "secreto del postmortem", "Escribir notas pide permiso de escritura")
	if strings.Contains(b, "Guardar la nota") {
		t.Error("un lector no ve el formulario de notas")
	}
	if w := post(t, e, "/equipo/jig/incidentes/2/notas", "nota=intruso"); w.Code != http.StatusForbidden {
		t.Errorf("un lector no escribe notas: %d", w.Code)
	}

	// Un anónimo ve la lista, pero no las notas.
	e.cookie = nil
	if w := e.get(t, "/equipo/jig/incidentes"); w.Code != 200 {
		t.Fatalf("lista anónima: %d", w.Code)
	}
	b = body(e.get(t, "/equipo/jig/incidentes/2"))
	mustContain(t, "anónimo", b, "Las notas son de los miembros del proyecto")
	if strings.Contains(b, "secreto del postmortem") {
		t.Error("el anónimo no debe leer las notas")
	}
	// Quien tiene sesión pero no es miembro (ni del proyecto ni de su organización) tampoco las lee, aunque el proyecto sea público:
	// ni el texto en el detalle, ni el recuento en la lista.
	nora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	b = body(e.get(t, "/equipo/jig/incidentes/2"))
	mustContain(t, "con sesión y sin ser miembro", b, "Las notas son de los miembros del proyecto o de su organización", "Tu cuenta no lo es")
	if strings.Contains(b, "secreto del postmortem") || strings.Contains(b, "Guardar la nota") {
		t.Error("quien no es miembro no lee ni escribe notas")
	}
	if l := body(e.get(t, "/equipo/jig/incidentes")); strings.Contains(l, "1 nota") {
		t.Errorf("la lista no cuenta notas a quien no es miembro: %s", l)
	}
	if w := post(t, e, "/equipo/jig/incidentes/2/notas", "nota=intruso"); w.Code != http.StatusForbidden {
		t.Errorf("quien no es miembro no escribe notas: %d", w.Code)
	}
	e.cookie = nil
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/incidentes/2/notas", strings.NewReader("nota=anonimo"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "http://localhost:8080")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("un anónimo no escribe notas: %d", rec.Code)
	}
}

func TestIncidentNotesSurviveWhenJigForgetsTheIncident(t *testing.T) {
	e := newIncidentesEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	u, _ := e.q.GetUserByHandle(ctx, "ana")
	if _, err := e.q.InsertIncidentNote(ctx, store.InsertIncidentNoteParams{ProjectID: p.ID, IncidentID: 77, AuthorID: &u.ID, Body: "lo de aquella vez"}); err != nil {
		t.Fatal(err)
	}
	w := e.get(t, "/equipo/jig/incidentes/77")
	if w.Code != 200 {
		t.Fatalf("incidente que jig ya no guarda pero tiene notas: %d", w.Code)
	}
	b := body(w)
	mustContain(t, "incidente olvidado", b, "jig ya no guarda este incidente", "lo de aquella vez")
	if strings.Contains(b, "Guardar la nota") {
		t.Error("no se escriben notas nuevas sobre un incidente que jig ya no conoce")
	}
}

func urlEnc(s string) string { return url.QueryEscape(s) }
