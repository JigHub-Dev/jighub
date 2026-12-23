package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

const statsTip = 8

// fakeEstadisticas es un jigd de juguete con lo que lee la pantalla Estadísticas: incidentes cerrados y uno abierto,
// una prueba inestable y corridas con conteos. Los tiempos van relativos a ahora para que no caduquen.
func fakeEstadisticas(t *testing.T, verifyOn bool) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jhe")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ms := func(ago time.Duration) int64 { return time.Now().Add(-ago).UnixMilli() }
	handler := func(op string) (any, *jigd.Error) {
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": statsTip, "folders": []any{}, "trunk": map[string]any{"tip": statsTip, "green": 5, "green_full": 5, "green_scope": "full", "incident": nil, "unfull": 2, "unverified": 2, "verifying": false}}, nil
		case "verify_status":
			if !verifyOn {
				return map[string]any{"enabled": false, "tip": statsTip, "reverts": []any{}, "history": []any{}, "test_history": []any{}, "stats": map[string]any{}}, nil
			}
			closedBy := 4
			return map[string]any{"enabled": true, "mode": "idle", "tip": statsTip, "unverified": 2, "unfull": 2,
				"green":    map[string]any{"tx": 5, "scope": "full", "time_ms": ms(time.Hour)},
				"incident": map[string]any{"id": 3, "reason": "tests_failed", "opened_ms": ms(30 * time.Minute), "green": 5, "tip": 7, "runs": 1, "summary": "falla TestRaro", "suspects": []int{7}, "tests": []string{}},
				"history": []any{
					map[string]any{"id": 1, "reason": "tests_failed", "opened_ms": ms(72 * time.Hour), "closed_ms": ms(70 * time.Hour), "closed_by": closedBy},
					map[string]any{"id": 2, "reason": "revert_not_clean", "opened_ms": ms(50 * time.Hour), "closed_ms": ms(49 * time.Hour)},
				},
				"reverts": []any{map[string]any{"tx": 3, "revert_tx": 4, "kind": "reverted", "agent": "bea", "motive": "x", "summary": "falló", "tests": []string{}, "time_ms": ms(48 * time.Hour)}},
				"stats":   map[string]any{"runs": 4, "green_runs": 2, "incidents": 3, "reverts": 1, "ms_broken_total": 12600000},
				"test_history": []any{
					map[string]any{"test": "pkg::TestRaro", "fails": 2, "flaky_passes": 3, "unstable": true, "last_ms": ms(2 * time.Hour)},
					map[string]any{"test": "pkg::TestFirme", "fails": 5, "flaky_passes": 0, "unstable": false, "last_ms": ms(26 * time.Hour)},
					map[string]any{"test": "pkg::TestAntigua", "fails": 9, "unstable": false, "last_ms": ms(60 * 24 * time.Hour)},
				}}, nil
		case "stats": // sin verificador, jig no tiene reversiones ni incidentes que contar
			rev := 0
			if verifyOn {
				rev = 1
			}
			group := func(key string, entered, reverted int, dir string) map[string]any {
				return map[string]any{"key": key, "entered": entered, "reverted": reverted, "incidents": 0, "trend": map[string]any{"direction": dir}}
			}
			return map[string]any{
				"totals":          map[string]any{"entered": 15, "reverted": rev, "incidents": 0, "reapplied": 0},
				"incidents_known": 0,
				"tables": map[string]any{
					"agent": map[string]any{"total_groups": 2, "groups": []any{group("bea", 12, rev, "up"), group("ana", 3, 0, "insufficient")}},
					"model": map[string]any{"total_groups": 1, "groups": []any{group("(sin modelo)", 15, rev, "flat")}},
				}}, nil
		case "runs":
			run := func(id int, ago time.Duration, ok bool, fail, flaky int) map[string]any {
				return map[string]any{"run_id": id, "scope": "full", "tip": 5, "started_ms": ms(ago + time.Minute), "finished_ms": ms(ago), "ok": ok, "covers": map[string]any{"from": 1, "to": 5}, "counts": map[string]any{"fail": fail, "flaky": flaky}}
			}
			return map[string]any{"project": "jig", "tip": statsTip, "kept": 3, "next_before": nil, "runs": []any{
				run(3, time.Hour, true, 0, 0), run(2, 48*time.Hour, false, 2, 1), run(1, 5*24*time.Hour, true, 0, 2)}}, nil
		case "log":
			return map[string]any{"project": "jig", "tip": statsTip, "records": []any{}}, nil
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
				var req struct{ ID, Op string }
				_ = json.Unmarshal(line, &req)
				res, e := handler(req.Op)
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

// newEstadisticasEnv levanta la web con ese jigd y un índice del tronco ya cargado:
// ana entra @1, @2 y @6 (y @7 hace 40 días), bea entra @3 (revertido en @4), @5 y @8 (hace 10 días).
func newEstadisticasEnv(t *testing.T, verifyOn bool) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, fakeEstadisticas(t, verifyOn))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}

	ctx := context.Background()
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, _ := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	add := func(tx int64, kind, agent string, ago time.Duration, of *int64) {
		at := pgtype.Timestamptz{Time: time.Now().Add(-ago), Valid: true}
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: kind, OfTx: of, Agent: agent, Motive: "m", Task: "tarea secreta del enjambre", Folder: "f", LandedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	three := int64(3)
	const h = time.Hour
	add(1, "land", "ana", 73*h, nil)
	add(2, "land", "ana", 72*h, nil)
	add(3, "land", "bea", 50*h, nil)
	add(4, "revert", "jigd", 49*h, &three)
	add(5, "land", "bea", 26*h, nil)
	add(6, "land", "ana", 10*time.Minute, nil)
	add(7, "land", "ana", 40*24*h, nil)
	add(8, "land", "bea", 10*24*h, nil)
	if err := q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: statsTip}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestStatsPageShowsTheFiveViews(t *testing.T) {
	e := newEstadisticasEnv(t, true)
	e.login(t)
	w := e.get(t, "/equipo/jig/estadisticas?dias=30")
	if w.Code != 200 {
		t.Fatalf("estadísticas: %d", w.Code)
	}
	b := body(w)
	for _, want := range []string{
		"href=\"/equipo/jig/estadisticas\"", // la pestaña en la navegación del proyecto
		"Tiempo en verde", "Tiempo roto", "hay un incidente abierto",
		"2 incidentes cerrados", "1 h 30 min", // recuperación media de 2 h y 1 h
		"Reversiones", "Lands por día",
		"6 lands en 30 días",
		"Pruebas inestables y las que más fallan", "pkg::TestRaro", "inestable", "pkg::TestFirme",
		"3 corridas en el rango: 1 en rojo y 2 con pruebas inestables",
		"Reversión por agente", "Reversión por modelo", "ana", "bea", "1 de 12 (8,3 %)", "0 de 3", "se revierte más", "pocos datos",
	} {
		if !strings.Contains(b, want) {
			t.Errorf("estadísticas: falta %q", want)
		}
	}
	if !regexp.MustCompile(`9\d,\d %`).MatchString(b) {
		t.Error("el porcentaje en verde debe verse con un decimal y coma")
	}
	if strings.Contains(b, "TestAntigua") {
		t.Error("una prueba sin actividad en el rango no debe salir")
	}
	if strings.Contains(b, "tarea secreta del enjambre") {
		t.Error("las estadísticas no muestran nombres de tareas")
	}
	if strings.Contains(b, "puntuación:") || strings.Contains(strings.ToLower(b), "ranking") {
		t.Error("no hay puntuaciones ni rankings")
	}
}

func TestStatsRangeParam(t *testing.T) {
	e := newEstadisticasEnv(t, true)
	e.login(t)
	cases := map[string]string{
		"?dias=7":   "5 lands en 7 días",
		"?dias=90":  "7 lands en 90 días",
		"":          "6 lands en 30 días",
		"?dias=999": "6 lands en 30 días", // un rango que no existe vuelve al de por defecto
		"?dias=x":   "6 lands en 30 días",
	}
	for q, want := range cases {
		if b := body(e.get(t, "/equipo/jig/estadisticas"+q)); !strings.Contains(b, want) {
			t.Errorf("%q: falta %q", q, want)
		}
	}
	b := body(e.get(t, "/equipo/jig/estadisticas?dias=7"))
	if !regexp.MustCompile(`aria-current="true">7 días</a>`).MatchString(b) {
		t.Error("el rango elegido se marca con aria-current")
	}
}

func TestStatsPublicProjectAnonymous(t *testing.T) {
	e := newEstadisticasEnv(t, true)
	if w := e.get(t, "/equipo/jig/estadisticas"); w.Code == 200 {
		t.Fatal("un proyecto privado no se ve sin sesión")
	}
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	w := e.get(t, "/equipo/jig/estadisticas")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("anónimo en proyecto público: %d", w.Code)
	}
	for _, want := range []string{"Tiempo en verde", "Reversión por agente"} {
		if !strings.Contains(b, want) {
			t.Errorf("anónimo: falta %q", want)
		}
	}
	if strings.Contains(b, "tarea secreta del enjambre") {
		t.Error("el anónimo no ve nombres de tareas")
	}
}

func TestStatsWithVerifierOff(t *testing.T) {
	e := newEstadisticasEnv(t, false)
	e.login(t)
	w := e.get(t, "/equipo/jig/estadisticas")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("estadísticas sin verificador: %d", w.Code)
	}
	if !strings.Contains(b, "El verificador está apagado") {
		t.Error("debe explicar que sin verificador no hay verde")
	}
	for _, no := range []string{"Tiempo en verde", "Recuperación media", "Pruebas inestables"} {
		if strings.Contains(b, no) {
			t.Errorf("sin verificador no debe salir %q", no)
		}
	}
	if !strings.Contains(b, "Lands por día") || !strings.Contains(b, "Reversión por agente") {
		t.Error("lo que sale del índice del tronco y de jig se ve igual")
	}
	if !strings.Contains(b, "no hay tasa ni tendencia que comparar") || strings.Contains(b, "Tendencia</th>") || strings.Contains(b, " %)") {
		t.Error("sin reversiones ni incidentes no se enseñan tasas ni tendencias")
	}
}

// Con el verificador encendido y sin incidentes, ni Estadísticas ni Verificación inventan un «menos de 1 s» roto.
func TestSinIncidentesNoHayTiempoRoto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	for _, path := range []string{"/equipo/jig/estadisticas", "/equipo/jig/verificacion"} {
		b := body(e.get(t, path))
		if !strings.Contains(b, "Sin incidentes") || strings.Contains(b, "menos de 1 s roto") || strings.Contains(b, "0 incidentes") {
			t.Errorf("%s: debe decir «Sin incidentes»", path)
		}
	}
}

// Lo de cada persona y los choques (trabajo que no entró) son de los miembros: quien solo puede leer un proyecto público no
// lo ve ni en las cifras de arriba ni en las tablas, tampoco después de que un miembro las haya calculado.
func TestStatsPersonasYChoquesSoloParaMiembros(t *testing.T) {
	e := newEstadisticasEnv(t, true)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	now := time.Now()
	for _, r := range []struct {
		ago time.Duration
		tip int64
	}{{80 * time.Hour, 0}, {5 * time.Minute, 5}} {
		if err := e.q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: now.Add(-r.ago).UnixMilli(), Ok: true, Scope: "full", Tip: r.tip}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.q.RecordLandClash(ctx, store.RecordLandClashParams{ProjectID: p.ID, Seq: 1, AtMs: now.UnixMilli(), Agent: "solo-choca", Paths: []string{"secreto/plan/a.txt"}}); err != nil {
		t.Fatal(err)
	}

	b := body(e.get(t, "/equipo/jig/estadisticas"))
	for _, want := range []string{"Cambios por agente", "Cambios por persona", "Cambios por carpeta", "Choques", "solo-choca", "secreto/plan/", "Quedaron en verde", "Hasta el verde"} {
		if !strings.Contains(b, want) {
			t.Errorf("miembro: falta %q", want)
		}
	}

	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	b = body(anon.get(t, "/equipo/jig/estadisticas"))
	if !strings.Contains(b, "Cambios por agente") {
		t.Error("quien puede leer el proyecto ve las cifras por agente")
	}
	for _, no := range []string{"Cambios por persona", "Choques", "solo-choca", "secreto/plan/"} {
		if strings.Contains(b, no) {
			t.Errorf("quien no es miembro no debe ver %q", no)
		}
	}
}

// La descarga en CSV pide lo mismo que la página: sin acceso no hay archivo, y sin ser miembro no hay personas.
func TestStatsCSV(t *testing.T) {
	e := newEstadisticasEnv(t, true)
	if w := e.get(t, "/equipo/jig/estadisticas?formato=csv"); w.Code == 200 {
		t.Fatal("un proyecto privado no se descarga sin sesión")
	}
	e.login(t)
	w := e.get(t, "/equipo/jig/estadisticas?formato=csv&dias=30")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") || !strings.Contains(body(w), "agente,ana,") {
		t.Fatalf("miembro: %d %s", w.Code, body(w))
	}
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	w = anon.get(t, "/equipo/jig/estadisticas?formato=csv")
	if w.Code != 200 || strings.Contains(body(w), "persona,") {
		t.Errorf("anónimo en público: %d %s", w.Code, body(w))
	}
}

// Las de otro tronco salen de jig; un tronco que no existe es un no, y sin acceso al proyecto también.
func TestStatsDeOtroTronco(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/estadisticas?tronco=v1&dias=90")
	if w.Code != 200 || !strings.Contains(body(w), "Lands por día") || strings.Contains(body(w), "Cambios por carpeta") {
		t.Fatalf("v1: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/estadisticas?tronco=v1&formato=csv"); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Errorf("csv de v1: %d %s", w.Code, body(w))
	}
	if w := e.get(t, "/equipo/jig/estadisticas?tronco=no-hay&formato=csv"); w.Code != 404 {
		t.Errorf("tronco que no existe: %d", w.Code)
	}
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	if w := anon.get(t, "/equipo/jig/estadisticas?tronco=v1&formato=csv"); w.Code == 200 {
		t.Error("un proyecto privado no se descarga sin sesión")
	}
}
