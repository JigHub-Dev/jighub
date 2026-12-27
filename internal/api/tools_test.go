package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// fakeJigd contesta cada petición con lo que devuelve handler.
// jigDetails es lo que un jigd de juguete manda como `error.details` junto a su código.
type jigDetails map[string]any

func fakeJigd(t *testing.T, handler func(op string, args map[string]any) (any, string)) *jigd.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "jh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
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
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID   string         `json:"id"`
					Op   string         `json:"op"`
					Args map[string]any `json:"args"`
				}
				_ = json.Unmarshal(line, &req)
				res, code := handler(req.Op, req.Args)
				resp := map[string]any{"id": req.ID}
				if code != "" {
					e := map[string]any{"code": code, "message": "no"}
					if d, ok := res.(jigDetails); ok {
						e["details"] = d
					} else if req.Op == "tree_files" { // como un jigd, que no la tiene: quien llama sigue con `tree`
						e["details"] = map[string]string{"reason": jigd.ReasonUnknownOp}
					}
					resp["ok"], resp["error"] = false, e
				} else {
					resp["ok"], resp["result"] = true, res
				}
				b, _ := json.Marshal(resp)
				_, _ = conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func jigHandler(op string, args map[string]any) (any, string) {
	switch op {
	case "show":
		if args["tx"].(float64) > 3 {
			return nil, "NotFound"
		}
		return map[string]any{"tx": 2, "parent": 1, "agent": "claude-ana", "kind": map[string]any{"type": "land"}, "files": 1, "links": map[string]any{"in": []any{}, "out": []any{}},
			"motive": "arregla el login", "task": "login", "has_notes": true, "time_unix_ms": 1797865682778,
			"agent_says": map[string]any{"motive": "arregla el login", "task": "login", "notes": map[string]any{"text": "notas largas"}},
			"server_saw": map[string]any{"check": map[string]any{"command": "make check", "duration_ms": 900}, "batch_size": 1, "verified": map[string]any{"ok": true}},
			"changes":    []any{map[string]any{"op": "modify", "path": "main.go", "size": 10}}}, ""
	case "diff":
		return map[string]any{"added": 1, "removed": 1, "files": []any{map[string]any{"path": "main.go", "op": "modify", "added": 1, "removed": 1, "diff": "@@ -1,1 +1,1 @@\n-viejo\n+nuevo\n"}}}, ""
	case "folders":
		return map[string]any{"project": "abierto", "tip": 3, "folders": []any{map[string]any{"folder": "abierto-01", "agent": "claude-ana", "state": "busy", "task": "login", "base_tx": 3, "paths": []string{"a.go"}, "draft_total": 1}},
			"trunk": map[string]any{"tip": 3, "green": 3, "unverified": 0, "incident": nil}}, ""
	case "tree":
		return map[string]any{"project": "abierto", "tx": 3, "path": "", "entries": []any{map[string]any{"name": "main.go", "path": "main.go", "kind": "file", "size": 10, "mode": "100644", "hash": "abc", "last_tx": 2}}}, ""
	case "cat":
		return map[string]any{"tx": 3, "path": "main.go", "kind": "file", "size": 5, "hash": "abc", "content": "hola\n", "encoding": "utf8", "offset": 0, "eof": true, "total": 5}, ""
	case "blame":
		return map[string]any{"project": "abierto", "path": "main.go", "tx": 3, "lines": 2, "ranges": []any{map[string]any{"from": 1, "to": 2, "tx": 2, "agent": "claude-ana", "motive": "arregla el login", "time_unix_ms": 1797865682778}}}, ""
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "idle", "green": map[string]any{"tx": 3, "scope": "full", "time_ms": 1797865682778}, "incident": nil, "tip": 3, "unverified": 0,
			"last_run": map[string]any{"ok": true, "duration_ms": 1000, "scope": "full", "tip": 3, "time_ms": 1797865682778}, "reverts": []any{}}, ""
	case "approvals":
		return map[string]any{"approvals": []any{map[string]any{"id": "A1", "agent": "claude-ana", "state": "pending", "motive": "toca zona",
			"reasons": []any{map[string]any{"kind": "zone", "zone": "deploy"}}, "paths": []any{map[string]any{"path": "deploy/x", "op": "add"}}, "created_unix_ms": 1797865682778}}}, ""
	}
	return nil, "InvalidArgument"
}

type recv struct {
	mu   sync.Mutex
	hits []http.Header
	body [][]byte
	srv  *httptest.Server
}

func newRecv() *recv {
	r := &recv{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits, r.body = append(r.hits, req.Header.Clone()), append(r.body, b)
		r.mu.Unlock()
		w.WriteHeader(204)
	}))
	return r
}

func (f *fixture) withTools(t *testing.T) *webhooks.Service {
	t.Helper()
	return f.withToolsJig(t, jigHandler)
}

// withToolsJig es withTools con un jigd falso propio.
func (f *fixture) withToolsJig(t *testing.T, handler func(op string, args map[string]any) (any, string)) *webhooks.Service {
	t.Helper()
	cs := conv.New(f.pool, f.q)
	ls := labels.New(f.q, cs)
	wh := webhooks.New(f.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	wh.Inline = true
	cs.SetHook(webhooks.Bridge{S: wh, Conv: cs}.Hook)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, handler), Conv: cs, Labels: ls, Reviews: review.New(f.q, cs), Webhooks: wh})
	return wh
}

func (f *fixture) seedTrunk(t *testing.T, p store.Project, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		agent := "claude-ana"
		if i%2 == 0 {
			agent = "otro"
		}
		if err := f.q.UpsertTrunkRecord(context.Background(), store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(i), Parent: int64(i - 1), Kind: "land", Agent: agent, Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChangesCodeAndImmutability(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.pub, 5)
	base := "/api/v1/projects/acme/abierto"

	// Lista por cursor, sin repetir: 5 cambios de 2 en 2, del más nuevo al más viejo.
	var got []float64
	url := base + "/changes?limit=2"
	for i := 0; i < 5; i++ {
		code, obj, arr, _ := f.get(url, "")
		if code != 200 {
			t.Fatalf("changes: %d %v", code, obj)
		}
		for _, v := range arr {
			got = append(got, v.(map[string]any)["tx"].(float64))
		}
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			break
		}
		url = base + "/changes?limit=2&cursor=" + next
	}
	if len(got) != 5 || got[0] != 5 || got[4] != 1 {
		t.Fatalf("recorrido: %v", got)
	}
	if _, _, arr, _ := f.get(base+"/changes?agent=otro", ""); len(arr) != 2 {
		t.Fatalf("filtro por agente: %v", arr)
	}
	if _, obj, _, _ := f.get(base+"/changes?label=nada", ""); errCode(obj) != "invalid" {
		t.Fatalf("etiqueta desconocida: %v", obj)
	}

	// Detalle: lo mutable se revalida; el diff de un @N es inmutable y público en un proyecto público.
	code, obj, _, h := f.get(base+"/changes/2", "")
	if code != 200 || obj["agent"] != "claude-ana" || obj["agent_says"].(map[string]any)["notes"] != "notas largas" || h.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("detalle: %d %v %v", code, obj, h)
	}
	code, obj, _, h = f.get(base+"/changes/2/diff", "")
	if code != 200 || h.Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("diff inmutable: %d %v", code, h)
	}
	if files := obj["files"].([]any); len(files) != 1 || !strings.Contains(files[0].(map[string]any)["diff"].(string), "+nuevo") {
		t.Fatalf("diff: %v", obj)
	}
	if code, obj, _, h := f.get(base+"/changes/99", ""); code != 404 || h.Get("Cache-Control") != "no-store" || errCode(obj) != "not_found" {
		t.Fatalf("@N inexistente: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(base+"/compare?from=3&to=1", ""); code != 400 {
		t.Fatalf("compare inválido: %d", code)
	}

	// Código: árbol, archivo (JSON y crudo) y autoría. Con ref fijo se puede guardar (en público, 5 minutos); con tip se revalida.
	code, obj, _, h = f.get(base+"/tree?ref=3", "")
	if code != 200 || len(obj["entries"].([]any)) != 1 || h.Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("tree: %d %v %v", code, obj, h)
	}
	if _, _, _, h := f.get(base+"/tree", ""); h.Get("Cache-Control") != "private, no-cache" {
		t.Fatal("la punta no es inmutable")
	}
	if code, obj, _, _ := f.get(base+"/file?path=main.go", ""); code != 200 || obj["content"] != "hola\n" || obj["encoding"] != "utf-8" {
		t.Fatalf("file: %d %v", code, obj)
	}
	req := httptest.NewRequest("GET", base+"/file?path=main.go&format=raw", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Body.String() != "hola\n" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("raw: %q %v", w.Body.String(), w.Header())
	}
	if code, _, _, _ := f.get(base+"/file?path=../x", ""); code != 400 {
		t.Fatalf("path con ..: %d", code)
	}
	code, obj, _, _ = f.get(base+"/blame?path=main.go&ref=3", "")
	if rg := obj["ranges"].([]any); code != 200 || len(rg) != 1 || rg[0].(map[string]any)["agent"] != "claude-ana" || rg[0].(map[string]any)["motive"] != "arregla el login" {
		t.Fatalf("blame: %d %v", code, obj)
	}

	// Privado: sin permiso, 404; con permiso, la caché es privada.
	f.seedTrunk(t, f.priv, 1)
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/changes/1/diff", ""); code != 404 {
		t.Fatalf("anónimo en privado: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if _, _, _, h := f.get("/api/v1/projects/acme/cerrado/changes/1/diff", ana); h.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("privado: %v", h.Get("Cache-Control"))
	}
	// 304 por ETag también en lo inmutable.
	_, _, _, h = f.get(base+"/changes/2/diff", "")
	req = httptest.NewRequest("GET", base+"/changes/2/diff", nil)
	req.Header.Set("If-None-Match", h.Get("ETag"))
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 304 {
		t.Fatalf("ETag del diff: %d", w.Code)
	}
}

func TestLandConversationLabelsReviewAndLive(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	f.seedTrunk(t, f.pub, 3)
	base := "/api/v1/projects/acme/abierto"
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	rd := f.token(t, f.beto, f.beto, authz.ProjectRead)
	cm := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	land := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)

	// Un webhook de chat a un receptor local: el comentario debe llegar.
	r := newRecv()
	defer r.srv.Close()
	code, obj, _ := f.send("POST", base+"/webhooks", land, `{"name":"chat","url":"`+r.srv.URL+`","format":"discord"}`)
	if code != 201 || !strings.HasPrefix(obj["secret"].(string), "whsec_") {
		t.Fatalf("crear webhook: %d %v", code, obj)
	}
	hid := obj["id"].(string)
	if ev := obj["events"].([]any); len(ev) < 4 {
		t.Fatalf("el chat parte con las excepciones: %v", ev)
	}
	code, obj, _ = f.send("PATCH", base+"/webhooks/"+hid, land, `{"events":["comment.created","verify.red"]}`)
	if code != 200 || len(obj["events"].([]any)) != 2 {
		t.Fatalf("editar eventos: %d %v", code, obj)
	}
	if l, _ := obj["labels"].([]any); l == nil || len(l) != 0 {
		t.Fatalf("sin filtro, labels es una lista vacía: %v", obj["labels"])
	}
	code, obj, _ = f.send("PATCH", base+"/webhooks/"+hid, land, `{"labels":["Bug"," seguridad"]}`)
	if l, _ := obj["labels"].([]any); code != 200 || len(l) != 2 || l[0] != "Bug" || l[1] != "seguridad" || len(obj["events"].([]any)) != 2 {
		t.Fatalf("poner el filtro por etiqueta: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/webhooks/"+hid, land, `{"labels":["a,b"]}`); code != 422 || errCode(obj) != "invalid" {
		t.Fatalf("etiqueta con coma: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", base+"/webhooks/"+hid, land, `{"labels":[]}`); code != 200 || len(obj["labels"].([]any)) != 0 {
		t.Fatalf("quitar el filtro: %d %v", code, obj)
	}

	// Conversación.
	if code, _, _ := f.send("POST", base+"/changes/2/comments", rd, `{"body":"hola"}`); code != 403 {
		t.Fatalf("comentar sin project.comment: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/changes/9/comments", cm, `{"body":"hola"}`); code != 404 {
		t.Fatalf("comentar un @N que no existe: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", base+"/changes/2/comments", cm, `{"body":"Revisa esto"}`)
	if code != 201 || len(obj["comments"].([]any)) != 1 {
		t.Fatalf("comentar: %d %v", code, obj)
	}
	tid := obj["id"].(string)
	code, obj, _ = f.send("POST", base+"/changes/2/comments", land, `{"body":"Hecho","thread_id":"`+tid+`"}`)
	if code != 201 || len(obj["comments"].([]any)) != 2 {
		t.Fatalf("responder: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/changes/2/comments", cm, `{"body":"x","path":"main.go","side":"new","line":99}`); code != 422 {
		t.Fatalf("línea fuera del diff: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", base+"/changes/2/comments", cm, `{"body":"aquí","path":"main.go","side":"new","line":1}`)
	if code != 201 || obj["comments"].([]any)[0].(map[string]any)["anchor"] == nil {
		t.Fatalf("comentario por línea: %d %v", code, obj)
	}
	if code, _, arr := f.send("GET", base+"/changes/2/comments", "", ""); code != 200 || len(arr) != 2 {
		t.Fatalf("hilos: %d %v", code, arr)
	}
	if r.count() != 3 {
		t.Fatalf("el webhook debía recibir 3 comentarios, recibió %d", r.count())
	}
	var dc map[string]any
	_ = json.Unmarshal(r.body[0], &dc)
	if emb := dc["embeds"].([]any)[0].(map[string]any); !strings.Contains(emb["title"].(string), "comentó") {
		t.Fatalf("formato Discord: %v", dc)
	}

	// Etiquetas y descripción: pide project.land.
	if code, _, _ := f.send("POST", base+"/labels", cm, `{"name":"x","color":"ff0000"}`); code != 403 {
		t.Fatalf("crear etiqueta sin settings: %d", code)
	}
	if code, obj, _ := f.send("POST", base+"/labels", land, `{"name":"importante","color":"#FF0000"}`); code != 201 || obj["color"] != "ff0000" {
		t.Fatalf("crear etiqueta: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", base+"/changes/2/labels/importante", cm, ""); code != 403 {
		t.Fatalf("etiquetar sin project.land: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/changes/2/labels/importante", land, ""); code != 204 {
		t.Fatalf("etiquetar: %d", code)
	}
	if code, _, _ := f.send("PUT", base+"/changes/2/labels/nada", land, ""); code != 404 {
		t.Fatalf("etiqueta inexistente: %d", code)
	}
	if code, _, arr := f.send("GET", base+"/changes?label=importante", "", ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["comments"].(float64) != 3 {
		t.Fatalf("filtro por etiqueta y comentarios: %d %v", code, arr)
	}
	if code, _, _ := f.send("PUT", base+"/changes/2/description", land, `{"body":"## Por qué\nEl login fallaba."}`); code != 200 {
		t.Fatalf("descripción: %d", code)
	}
	if _, obj, _ := f.send("GET", base+"/changes/2", "", ""); obj["description"] != "## Por qué\nEl login fallaba." || obj["comments"].(float64) != 3 || obj["review"] != "sin-revisar" {
		t.Fatalf("detalle enriquecido: %v", obj)
	}
	// Revisión.
	if code, _, _ := f.send("POST", base+"/changes/2/reviews", land, `{"state":"concern"}`); code != 422 {
		t.Fatalf("reparo sin texto: %d", code)
	}
	code, obj, _ = f.send("POST", base+"/changes/2/reviews", land, `{"state":"concern","body":"falta una prueba"}`)
	if code != 201 {
		t.Fatalf("reparo: %d %v", code, obj)
	}
	if _, obj, _ := f.send("GET", base+"/changes/2", "", ""); obj["review"] != "con-reparos" {
		t.Fatalf("estado de revisión: %v", obj["review"])
	}
	if code, _, _ := f.send("POST", base+"/reviews/"+obj["id"].(string)+"/resolve", land, `{}`); code != 204 {
		t.Fatalf("resolver: %d", code)
	}

	// Enjambre, verificación, aprobaciones, eventos y notificaciones.
	if code, obj, _ := f.send("GET", base+"/swarm", "", ""); code != 200 || obj["status"] != "green" || obj["agents_working"].(float64) != 1 {
		t.Fatalf("swarm: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/verification", "", ""); code != 200 || obj["status"] != "green" || obj["green"].(map[string]any)["tx"].(float64) != 3 {
		t.Fatalf("verification: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/trunk", "", ""); code != 200 || obj["tip"].(float64) != 3 || obj["status"] != "green" {
		t.Fatalf("trunk: %d %v", code, obj)
	}
	// Sin token, un proyecto público enseña cuántos trabajan y el verde, pero ni carpetas ni aprobaciones (COMUNIDAD §7 y decisión 7).
	if _, obj, _ := f.send("GET", base+"/swarm", "", ""); len(obj["folders"].([]any)) != 0 {
		t.Fatalf("swarm anónimo no lleva carpetas: %v", obj["folders"])
	}
	if code, obj, arr := f.send("GET", base+"/approvals?state=pending", "", ""); code != 401 || arr != nil {
		t.Fatalf("approvals anónimo: %d %v %v", code, obj, arr)
	}
	if code, _, arr := f.send("GET", base+"/approvals?state=pending", land, ""); code != 200 || len(arr) != 1 {
		t.Fatalf("approvals con token: %d %v", code, arr)
	}
	if code, obj, arr := f.send("GET", base+"/events", "", ""); code != 200 || arr == nil || obj["next_cursor"] == nil {
		t.Fatalf("events: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", "/api/v1/user/notifications", rd, ""); code != 403 {
		t.Fatalf("notificaciones sin user.read: %d", code)
	}
	nt := f.token(t, f.beto, f.beto, authz.UserRead)
	if code, obj, arr := f.send("GET", "/api/v1/user/notifications", nt, ""); code != 200 || arr == nil {
		t.Fatalf("notificaciones: %d %v", code, obj)
	}

	// Webhooks: permisos, historial, reenvío y pausa.
	if code, _, _ := f.send("GET", base+"/webhooks", cm, ""); code != 403 {
		t.Fatalf("listar webhooks sin project.settings: %d", code)
	}
	if code, _, arr := f.send("GET", base+"/webhooks", land, ""); code != 200 || len(arr) != 1 || arr[0].(map[string]any)["secret"] != nil {
		t.Fatalf("listar webhooks no devuelve el secreto: %d %v", code, arr)
	}
	if code, _, _ := f.send("POST", base+"/webhooks", land, `{"name":"mal","url":"http://ejemplo.com/x"}`); code != 201 {
		t.Fatalf("con AllowPrivate la http vale: %d", code)
	}
	code, obj, _ = f.send("POST", base+"/webhooks/"+hid+"/ping", land, "")
	if code != 202 || obj["state"] != "delivered" {
		t.Fatalf("ping: %d %v", code, obj)
	}
	code, _, arr := f.send("GET", base+"/webhooks/"+hid+"/deliveries?limit=2", land, "")
	if code != 200 || len(arr) != 2 {
		t.Fatalf("historial: %d %v", code, arr)
	}
	did := arr[0].(map[string]any)["id"].(string)
	if code, obj, _ := f.send("GET", base+"/webhooks/"+hid+"/deliveries/"+did, land, ""); code != 200 || obj["payload"] == nil || obj["attempt_log"] == nil {
		t.Fatalf("detalle de entrega: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/webhooks/"+hid+"/deliveries/"+did+"/redeliver", land, ""); code != 202 || obj["redelivery_of"] != did {
		t.Fatalf("reenviar: %d %v", code, obj)
	}
	for i := 3; i <= webhooks.MaxManualPerMinute+1; i++ { // el ping y el reenvío de arriba ya cuentan para el cupo del minuto
		code, obj, _ = f.send("POST", base+"/webhooks/"+hid+"/ping", land, "")
		if i <= webhooks.MaxManualPerMinute && code != 202 {
			t.Fatalf("ping %d: %d %v", i, code, obj)
		}
	}
	if code != 429 || !strings.Contains(fmt.Sprint(obj), "pruebas y reenvíos") { // no el límite general de la API
		t.Fatalf("cupo de pruebas: %d %v", code, obj)
	}
	if code, _, _ := f.send("POST", base+"/webhooks/"+hid+"/rotate-secret", land, ""); code != 200 {
		t.Fatalf("rotar: %d", code)
	}
	// Un webhook de otro proyecto no es accesible desde este.
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/webhooks/"+hid, land, ""); code != 404 {
		t.Fatalf("webhook de otro proyecto: %d", code)
	}
	if code, _, _ := f.send("DELETE", base+"/webhooks/"+hid, land, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	_ = wh
}

func (r *recv) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.hits) }
