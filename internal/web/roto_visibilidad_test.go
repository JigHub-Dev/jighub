package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// rotoJigd es fakeIncidentes con un tronco de versión también roto, motivos y tareas con una clave dentro y la salida de la
// corrida que falló. Con sinCulpable el verificador solo da sospechosos, en principal y en el tronco.
func rotoJigd(t *testing.T, clave string, sinCulpable *atomic.Bool) *jigd.Client {
	t.Helper()
	base := fakeIncidentes(t, time.Now())
	incident := func(id int) map[string]any {
		in := map[string]any{"id": id, "reason": "tests_failed", "opened_ms": time.Now().Add(-time.Minute).UnixMilli(), "green": 2, "tip": 6, "runs": 1,
			"summary": "pánico en TestRaro", "suspects": []int{6, 5}, "tests": []string{"pkg::TestRaro"}}
		if !sinCulpable.Load() {
			in["responsible"] = map[string]any{"agent": "ana", "folder": "f", "motive": "zzmotivo " + clave, "task": "zztarea " + clave, "tx": 6}
		}
		return in
	}
	override := func(op string, args map[string]any) (any, bool) {
		trunk, _ := args["trunk"].(string)
		switch op {
		case "trunks":
			return map[string]any{"project": "jig", "open": 1, "max": 8, "trunks": []any{
				map[string]any{"name": "principal", "state": "abierto", "purpose": "", "origin": nil, "tip": 6, "green": 2, "green_full": 2, "incident": 3},
				map[string]any{"name": "v1", "state": "abierto", "purpose": "mantenimiento", "origin": map[string]any{"trunk": "principal", "tx": 1}, "tip": 6, "green": 2,
					"green_full": nil, "incident": 7, "keep": true, "created_by": "ana", "created_ms": 1797865682778, "idle_close_ms": nil, "closes_at_ms": nil, "grafted_changes": []any{},
					"pending_graft": map[string]any{"to": "principal", "ranges": []any{}, "count": 0}},
			}}, true
		case "verify_status":
			id := 3
			if trunk == "v1" {
				id = 7
			}
			return map[string]any{"enabled": true, "mode": "manual", "tip": 6, "incident": incident(id), "running": nil, "reverts": []any{}}, true
		case "folders":
			return map[string]any{"project": "jig", "tip": 6, "folders": []any{},
				"trunk": map[string]any{"tip": 6, "green": 2, "green_full": 2, "green_scope": "full", "incident": incident(3), "unfull": 0, "unverified": 4, "verifying": false}}, true
		case "log":
			var rs []any
			for tx := 6; tx >= 1; tx-- {
				rs = append(rs, map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f",
					"motive": "zzmotivo " + clave, "task": "zztarea " + clave, "links": 0, "has_notes": false, "time_unix_ms": 1797865682778})
			}
			return map[string]any{"project": "jig", "tip": 6, "records": rs}, true
		case "runs":
			return map[string]any{"project": "jig", "tip": 6, "kept": 1, "next_before": nil, "runs": []any{
				map[string]any{"run_id": 3, "scope": "full", "tip": 6, "started_ms": 1797865600000, "finished_ms": 1797865682778, "ok": false,
					"covers": map[string]any{"from": 5, "to": 6}, "counts": map[string]any{"fail": 1, "flaky": 0}, "output": "salida-de-la-corrida\n"},
			}}, true
		}
		return nil, false
	}
	dir, _ := os.MkdirTemp("", "jr")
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
				if res, ok := override(req.Op, req.Args); ok {
					resp["result"] = res
				} else {
					var raw json.RawMessage
					if err := base.Call(context.Background(), req.Op, req.Args, &raw); err != nil {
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

// Lo que dice qué rompió un tronco, el botón de revertir a un sospechoso y las pruebas que fallaron respetan quién puede leer el
// proyecto, quién es miembro y quién puede revertir. Las direcciones son las que llevan los avisos y los webhooks.
func TestQueRompioRespetaQuienMira(t *testing.T) {
	const clave = "AKIA" + "Q7RXM2PL9KD4WZTN"
	var sinCulpable atomic.Bool
	ctx := context.Background()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, rotoJigd(t, clave, &sinCulpable))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	owner := e.cookie
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// Lo guardado del tronco: la página del incidente saca de aquí el motivo y la tarea.
	for _, tx := range []int64{5, 6} {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "ana",
			Motive: "zzmotivo " + clave, Task: "zztarea " + clave, Folder: "f", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	nora, lola := mk("nora"), mk("lola") // nora: solo cuenta; lola: lectora del proyecto, miembro que no puede revertir
	e.lectorDeJig(t, lola.ID)
	como := map[string]func(){
		"anónimo":  func() { e.cookie = nil },
		"de fuera": func() { e.sessionFor(t, nora.ID) },
		"lectora":  func() { e.sessionFor(t, lola.ID) },
		"dueña":    func() { e.cookie = owner },
	}
	const caja, incidente, cambio = "/equipo/jig/troncos/ver?tronco=v1", "/equipo/jig/incidentes/3", "/equipo/jig/cambio/6"
	ver := func(quien, ruta string) (int, string) {
		t.Helper()
		como[quien]()
		w := e.get(t, ruta)
		return w.Code, sinRecursos(body(w))
	}
	const salida, prueba, boton = "salida-de-la-corrida", "pkg/raro_test.go", "/revertir"

	for _, visibilidad := range []string{"private", "public"} {
		if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: visibilidad}); err != nil {
			t.Fatal(err)
		}
		for _, sin := range []bool{false, true} {
			sinCulpable.Store(sin)
			srv.AdvanceCacheForTest(time.Minute)
			for _, quien := range []string{"anónimo", "de fuera", "lectora", "dueña"} {
				caso := visibilidad + ", sin culpable " + map[bool]string{false: "no", true: "sí"}[sin] + ", " + quien
				fuera := quien == "anónimo" || quien == "de fuera"
				for _, ruta := range []string{caja, incidente, cambio} {
					code, b := ver(quien, ruta)
					if fuera && visibilidad == "private" {
						if code == http.StatusOK || strings.Contains(b, clave) || strings.Contains(b, "incidente-7") || strings.Contains(b, prueba) ||
							strings.Contains(b, salida) || strings.Contains(b, "zzmotivo") || strings.Contains(b, "zztarea") {
							t.Errorf("%s: %s no debe enseñar nada (%d)", caso, ruta, code)
						}
						continue
					}
					if code != http.StatusOK {
						t.Errorf("%s: %s: %d", caso, ruta, code)
						continue
					}
					if fuera && strings.Contains(b, clave) {
						t.Errorf("%s: %s enseña la clave sin tapar", caso, ruta)
					}
					if quien != "dueña" && strings.Contains(b, boton) {
						t.Errorf("%s: %s ofrece revertir", caso, ruta)
					}
					switch ruta {
					case caja:
						if !strings.Contains(b, `id="incidente-7"`) || !strings.Contains(b, "zzmotivo") {
							t.Errorf("%s: falta el recuadro de qué lo rompió", caso)
						}
						if !fuera && !strings.Contains(b, clave) {
							t.Errorf("%s: un miembro lee el motivo tal cual", caso)
						}
					case incidente:
						// La tarea solo sale con culpable señalado.
						if !strings.Contains(b, "zzmotivo") || !fuera && !sin && !strings.Contains(b, "zztarea "+clave) {
							t.Errorf("%s: falta el motivo o la tarea del incidente", caso)
						}
						if quien == "dueña" && !strings.Contains(b, "/equipo/jig/cambio/6"+boton) {
							t.Errorf("%s: falta revertir @6", caso)
						}
						if quien == "dueña" && sin && !strings.Contains(b, "/equipo/jig/cambio/5"+boton) {
							t.Errorf("%s: falta revertir al sospechoso @5", caso)
						}
					case cambio:
						for _, s := range []string{salida, prueba} {
							if strings.Contains(b, s) == fuera {
								t.Errorf("%s: %q en el resumen del cambio, al revés", caso, s)
							}
						}
					}
				}
			}
		}
	}
}
