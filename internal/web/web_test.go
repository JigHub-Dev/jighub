package web_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// fakeState es lo que el jigd de juguete recuerda de las operaciones de escritura de P6 y P11.
type fakeState struct {
	// hook contesta antes que el jigd de juguete las operaciones que diga (ok); se llama con mu tomado.
	hook         func(op string, args map[string]any) (res any, e *jigd.Error, ok bool)
	mu           sync.Mutex
	copies       []string
	lastCopy     map[string]any
	revoked      []string // `runner_revoke`
	cats         int      // archivos pedidos con `cat`
	origins      map[string]any
	files        map[string]string // archivos extra del tronco que `cat` entrega (los pone la prueba que los necesita)
	at           map[string]string // lo que hay en un proyecto y un @N concretos («proyecto:N:ruta»)
	created      map[string]int64  // cuándo dice `project_info` que se creó cada proyecto
	down         bool              // jig no contesta a nada
	ops          []string          // todas las operaciones recibidas, en orden
	noShow       bool              // `show` falla: el índice de rutas no puede ponerse al día
	copyFail     *jigd.Error       // jig rechaza la siguiente copia sin escribir nada
	copyLost     bool              // jig copia pero la respuesta se pierde
	bytes        map[string]int64  // lo que `usage` dice que ocupa cada proyecto
	quotas       map[string]int64  // los topes que puso `project_quota`
	landFail     *jigd.Error       // jig rechaza los `land` que no son ensayos
	lands        []map[string]any  // los `land` que sí entraron
	extra        string            // otro archivo que toca el @2, además de a.go
	backups      []any             // lo que lista `usage` sin `project`: copias de proyectos borrados
	usageHold    chan struct{}     // `usage` espera a que se cierre; nil: contesta
	usageEntered chan struct{}     // avisa de que un `usage` está esperando
	blame        []any             // los tramos que da `blame` de a.go; nil: jig no lo contesta
	reglas       bool              // el `[scan]` de `jig` no se entiende: hay reglas y jighub frena (conReglas)
}

func (st *fakeState) conReglas() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.reglas = true
}

// errDropped hace que el jigd de juguete cierre la conexión sin contestar.
var errDropped = &jigd.Error{Code: "dropped"}

// lastJigd es el estado del último fakeJigd creado (las pruebas de web no corren en paralelo).
var lastJigd *fakeState

// fakeJigd es un jigd de juguete con un proyecto `jig` de 3 cambios (@2 revertido por @3, @verde en @1).
// publicIn es el `project_access` del jigd de juguete (nombre de proyecto -> público); lo leen las pruebas de visibilidad.
var (
	accessMu sync.Mutex
	publicIn = map[string]bool{}
	// onAccessRead, si no es nil, corre en cada lectura de `project_access` antes de contestar: la prueba puede parar a jig ahí.
	onAccessRead func(project string)
)

// fakeTemplates son archivos de `.jighub/ISSUE_TEMPLATE/` (nombre -> contenido) que el jigd de juguete sirve en `tree` y
// `cat`; vacío, el directorio no existe y el proyecto ofrece las plantillas de fábrica. Lo fija cada prueba.
var (
	templatesMu   sync.Mutex
	fakeTemplates = map[string]string{}
)

func setFakeTemplates(t *testing.T, files map[string]string) {
	t.Helper()
	templatesMu.Lock()
	fakeTemplates = files
	templatesMu.Unlock()
	t.Cleanup(func() {
		templatesMu.Lock()
		fakeTemplates = map[string]string{}
		templatesMu.Unlock()
	})
}

func fakeJigd(t *testing.T, blobDir string) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	readme := filepath.Join(blobDir, "readme-blob")
	_ = os.WriteFile(readme, []byte("# Hola\n\nUn <script>alert(1)</script> proyecto.\n"), 0o644)
	rec := func(tx int, agent, motive string, kind map[string]any) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agent, "kind": kind, "files": 1, "folder": "f", "motive": motive,
			"task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778}
	}
	records := []map[string]any{
		rec(3, "jigd", "reversión de @2", map[string]any{"type": "revert", "of": 2}),
		rec(2, "ana", "rompe una prueba", map[string]any{"type": "land"}),
		rec(1, "ana", "primero", map[string]any{"type": "land"}),
	}
	marks := []any{}
	st := &fakeState{origins: map[string]any{}, bytes: map[string]int64{}, quotas: map[string]int64{}}
	lastJigd = st
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		if op == "usage" { // fuera del cerrojo: las demás operaciones siguen
			st.mu.Lock()
			hold, entered := st.usageHold, st.usageEntered
			st.mu.Unlock()
			if hold != nil {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-hold
			}
		}
		if _, write := args["public"]; op == "project_access" && !write { // fuera del cerrojo: parado, lo demás sigue
			accessMu.Lock()
			hook := onAccessRead
			accessMu.Unlock()
			if hook != nil {
				name, _ := args["project"].(string)
				hook(name)
			}
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.down {
			return nil, errDropped
		}
		if st.hook != nil {
			if res, e, ok := st.hook(op, args); ok {
				return res, e
			}
		}
		switch op {
		case "trunks": // solo `principal`, con la forma que da jig
			return map[string]any{"project": "jig", "open": 1, "max": 8, "trunks": []any{map[string]any{"name": "principal", "state": "abierto", "purpose": "", "origin": nil,
				"tip": 3, "green": 1, "green_full": 1, "incident": nil, "created_ms": nil, "created_by": nil, "closed_ms": nil, "closed_reason": nil, "grafted_to": nil,
				"keep": true, "busy_folders": 0, "idle_close_ms": nil, "closes_at_ms": nil}}}, nil
		case "markers":
			return map[string]any{"project": "jig", "tip": 3, "reserved": []any{map[string]any{"name": "verde", "tx": 1}, map[string]any{"name": "verde-completo", "tx": 1}, map[string]any{"name": "punta", "tx": 3}}, "markers": marks, "deleted": []any{}}, nil
		case "mark_create":
			for _, m := range marks {
				if m.(map[string]any)["name"] == args["name"] {
					return nil, &jigd.Error{Code: "Conflict", Message: "el nombre ya se usó"}
				}
			}
			marks = append(marks, map[string]any{"name": args["name"], "kind": args["kind"], "tx": args["tx"], "reason": args["reason"], "created_by": args["agent"], "created_ms": 1797865682778, "protected": false})
			return map[string]any{"project": "jig"}, nil
		case "mark_delete":
			for i, m := range marks {
				if m.(map[string]any)["name"] == args["name"] {
					marks = append(marks[:i], marks[i+1:]...)
					return map[string]any{"project": "jig", "deleted": args["name"]}, nil
				}
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe ese marcador"}
		case "mark_move":
			for _, m := range marks {
				if mm := m.(map[string]any); mm["name"] == args["name"] {
					if mm["kind"] == "fixed" {
						return nil, &jigd.Error{Code: "Conflict", Message: "un marcador fijo no se mueve"}
					}
					mm["tx"] = args["tx"]
					return map[string]any{"project": "jig"}, nil
				}
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe ese marcador"}
		case "runner_revoke":
			id, _ := args["id"].(string)
			st.revoked = append(st.revoked, id)
			return map[string]any{"revoked": true, "requeued": 0}, nil
		case "ping":
			return map[string]any{"ok": true, "capabilities": []string{jigd.CapLandFilesBase}}, nil
		case "usage":
			name, _ := args["project"].(string)
			if name == "" { // las copias de proyectos borrados
				return map[string]any{"delete_backups": append([]any{}, st.backups...)}, nil
			}
			res := map[string]any{"project": name, "bytes": st.bytes[name], "changes": 3, "quota_bytes": nil}
			if q := st.quotas[name]; q > 0 {
				res["quota_bytes"] = q
			}
			return res, nil
		case "project_quota":
			name, _ := args["project"].(string)
			q, _ := args["quota_bytes"].(float64)
			st.quotas[name] = int64(q)
			return map[string]any{"project": name}, nil
		case "land": // unir una propuesta; con dry_run es la sonda de act_as
			if args["dry_run"] == true {
				return map[string]any{"dry_run": true, "landed": false, "clean": true}, nil
			}
			if st.landFail != nil {
				return nil, st.landFail
			}
			st.lands = append(st.lands, args)
			return map[string]any{"landed": true, "tx": 4, "parent": 3}, nil
		case "projects":
			names := append([]string{"jig"}, st.copies...)
			pub := []string{}
			accessMu.Lock()
			for n, p := range publicIn {
				if p {
					pub = append(pub, n)
				}
			}
			accessMu.Unlock()
			return map[string]any{"projects": names, "public": pub, "origins": st.origins}, nil
		case "project_copy": // P6: crea un proyecto nuevo con los mismos registros
			as, _ := args["as"].(string)
			from, _ := args["project"].(string)
			if from != "jig" || as == "" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe el proyecto " + from}
			}
			if st.copyFail != nil {
				return nil, st.copyFail
			}
			st.copies = append(st.copies, as)
			st.lastCopy = args
			cut := int64(3)
			if u, ok := args["until"].(float64); ok {
				cut = int64(u)
			}
			origin := map[string]any{"project": from, "trunk": "principal", "cut_tx": cut, "share_store": "clone", "notes_copied": true}
			st.origins[as] = origin
			if st.copyLost {
				return nil, errDropped
			}
			return map[string]any{"project": as, "origin": origin, "tip": cut}, nil
		case "project_info":
			name, _ := args["project"].(string)
			if st.reglas && name == "jig" {
				return map[string]any{"project": name, "scan": scanRoto, "tip": 3}, nil
			}
			if ms := st.created[name]; ms != 0 {
				return map[string]any{"project": name, "created_unix_ms": ms, "tip": 3}, nil
			}
			o, ok := st.origins[name]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe el proyecto " + name}
			}
			return map[string]any{"project": name, "origin": o, "tip": 3}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{map[string]any{"folder": "jig-01", "state": "busy", "agent": "ana", "base_tx": 3, "paths": []string{}}},
				"trunk": map[string]any{"tip": 3, "green": 1, "green_full": 1, "green_scope": "full", "incident": nil, "unfull": 2, "unverified": 2, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 3, "reverts": []any{map[string]any{"tx": 2, "revert_tx": 3, "kind": "reverted", "agent": "ana", "motive": "x", "summary": "falló", "tests": []string{}, "time_ms": 1}}}, nil
		case "runs":
			return map[string]any{"project": "jig", "tip": 3, "kept": 1, "next_before": nil, "runs": []any{
				map[string]any{"run_id": 1, "scope": "full", "tip": 3, "started_ms": time.Now().Add(-time.Hour).UnixMilli(), "finished_ms": time.Now().Add(-time.Hour).UnixMilli(), "ok": true, "covers": map[string]any{"from": 1, "to": 3}, "counts": map[string]any{"fail": 0, "flaky": 0}}}}, nil
		case "log":
			from, to, limit := int(num(args["from"])), int(num(args["to"])), int(num(args["limit"]))
			out := []map[string]any{}
			for _, r := range records {
				tx := r["tx"].(int)
				if (to == 0 || tx <= to) && tx >= from && len(out) < limit {
					out = append(out, r)
				}
			}
			return map[string]any{"project": "jig", "tip": 3, "records": out}, nil
		case "show":
			tx := int(num(args["tx"]))
			if st.noShow || tx < 1 || tx > 3 {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			r := records[3-tx]
			changes := []any{map[string]any{"op": "modify", "path": "a.go", "size": 10}}
			if st.extra != "" {
				changes = append(changes, map[string]any{"op": "modify", "path": st.extra, "size": 10})
			}
			return map[string]any{"tx": tx, "parent": tx - 1, "agent": r["agent"], "kind": r["kind"], "motive": r["motive"], "task": "t", "folder": "f",
				"time_unix_ms": 1797865682778, "files": 1, "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": r["motive"], "notes": map[string]any{"text": "Nota **larga** con `--flag`", "bytes": 5}},
				"server_saw": map[string]any{"batch_size": 1, "check": map[string]any{"command": "go build", "duration_ms": 7}},
				"changes":    changes}, nil
		case "diff":
			if args["tx"] == "@0..@2" && args["stat"] == true { // un rango que jig tarda en contar
				time.Sleep(600 * time.Millisecond)
			}
			if args["tx"] == "@1..@2" { // un cambio grande: jig solo manda el texto de los primeros; big.go se pide aparte
				big := map[string]any{"path": "big.go", "op": "add", "added": 1, "removed": 0}
				if args["path"] == "big.go" && args["all"] == true {
					big["diff"] = "--- /dev/null\n+++ b/big.go\n@@ -0,0 +1 @@\n+grande\n"
					return map[string]any{"label": map[string]any{"kind": "range"}, "next": nil, "files": []any{big}}, nil
				}
				return map[string]any{"label": map[string]any{"kind": "range"}, "matching": 2, "shown": 1, "hidden": 1, "next": nil, "files": []any{big}}, nil
			}
			return map[string]any{"label": map[string]any{"kind": "tx", "tx": 2, "motive": "m"}, "matching": 1, "shown": 1, "next": nil, "files": []any{
				map[string]any{"path": "a.go", "op": "modify", "added": 1, "removed": 1, "diff": "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n"}}}, nil
		case "blame":
			if st.blame == nil {
				break
			}
			if args["path"] != "a.go" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			return map[string]any{"project": "jig", "path": "a.go", "tx": args["tx"], "lines": 3, "ranges": st.blame}, nil
		case "trunk_blobs": // las descargas leen por grupos, por la huella que da `tree`
			blobs := []any{}
			wanted, _ := args["hashes"].([]any)
			for _, h := range wanted {
				var data []byte
				switch h {
				case "h-leeme":
					data, _ = os.ReadFile(readme)
				case "h-a":
					data = []byte("package a")
				default:
					return nil, &jigd.Error{Code: "NotFound", Message: "ese contenido no es del árbol"}
				}
				blobs = append(blobs, map[string]any{"hash": h, "data": base64.StdEncoding.EncodeToString(data), "next": nil})
			}
			return map[string]any{"blobs": blobs}, nil
		case "cat":
			st.cats++
			if text, ok := st.at[fmt.Sprintf("%v:%d:%v", args["project"], int(num(args["tx"])), args["path"])]; ok {
				return map[string]any{"tx": args["tx"], "path": args["path"], "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
					"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
			}
			if path, _ := args["path"].(string); strings.HasPrefix(path, ".jighub/ISSUE_TEMPLATE/") {
				templatesMu.Lock()
				text, ok := fakeTemplates[strings.TrimPrefix(path, ".jighub/ISSUE_TEMPLATE/")]
				templatesMu.Unlock()
				if ok {
					return map[string]any{"tx": 3, "path": path, "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
						"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
				}
			}
			if args["path"] == "README.md" {
				text, _ := os.ReadFile(readme)
				return map[string]any{"tx": 3, "path": "README.md", "kind": "file", "size": len(text), "hash": "h-leeme", "mode": "0644",
					"content": string(text), "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
			}
			if fp, _ := args["path"].(string); st.files[fp] != "" {
				text := st.files[fp]
				return map[string]any{"tx": 3, "path": args["path"], "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
					"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
			}
			if args["path"] == "CODEOWNERS" {
				text := "# dueños del proyecto\n*.go @robot-x @bea\n/docs/ @carla\n"
				return map[string]any{"tx": 3, "path": "CODEOWNERS", "kind": "file", "size": len(text), "hash": "h", "mode": "0644",
					"content": text, "encoding": "utf8", "offset": 0, "length": len(text), "eof": true}, nil
			}
			if args["path"] == "src/a.go" { // el árbol lo lista: los empaquetados (tar.gz, zip) lo leen
				return map[string]any{"tx": 3, "path": "src/a.go", "kind": "file", "size": 9, "hash": "h-a", "mode": "0644",
					"content": "package a", "encoding": "utf8", "offset": 0, "length": 9, "eof": true}, nil
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
		case "approval_policy": // una zona delicada: los .go
			return map[string]any{"project": "jig", "enabled": true, "zones": []any{map[string]any{"name": "nucleo", "paths": []string{"*.go"}}}, "sensitive_commands": []string{}, "source": map[string]any{"file": "jig.toml", "tx": 3}}, nil
		case "zone_for":
			p, _ := args["path"].(string)
			if strings.HasSuffix(p, ".go") {
				return map[string]any{"path": p, "zones": []any{map[string]any{"zone": "nucleo", "rule": []string{"*.go"}}}, "held": true}, nil
			}
			return map[string]any{"path": p, "zones": []any{}, "held": false}, nil
		case "tree":
			arboles.Add(1)
			switch args["path"] {
			case ".jighub/ISSUE_TEMPLATE":
				templatesMu.Lock()
				defer templatesMu.Unlock()
				if len(fakeTemplates) == 0 {
					return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
				}
				entries := []any{}
				for name, text := range fakeTemplates {
					entries = append(entries, map[string]any{"name": name, "path": ".jighub/ISSUE_TEMPLATE/" + name, "kind": "file", "size": len(text), "mode": "0644", "hash": "h", "last_tx": 1, "files": 0})
				}
				return map[string]any{"project": "jig", "tx": 3, "path": ".jighub/ISSUE_TEMPLATE", "entries": entries}, nil
			case nil, "":
				return map[string]any{"project": "jig", "tx": 3, "path": "", "entries": []any{
					map[string]any{"name": "src", "path": "src", "kind": "dir", "size": 9, "mode": "0755", "hash": nil, "last_tx": 1, "files": archivosEnSrc.Load()},
					map[string]any{"name": "README.md", "path": "README.md", "kind": "file", "size": 47, "mode": "0644", "hash": "h-leeme", "last_tx": 3, "files": 0}}}, nil
			case "src":
				return map[string]any{"project": "jig", "tx": 3, "path": "src", "entries": []any{
					map[string]any{"name": "a.go", "path": "src/a.go", "kind": "file", "size": 9, "mode": "0644", "hash": "h-a", "last_tx": 1, "files": 0}}}, nil
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
		}
		if op == "project_access" {
			name, _ := args["project"].(string)
			accessMu.Lock()
			defer accessMu.Unlock()
			if v, ok := args["public"].(bool); ok {
				publicIn[name] = v
			}
			return map[string]any{"project": name, "public": publicIn[name]}, nil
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
				st.mu.Lock()
				st.ops = append(st.ops, req.Op)
				st.mu.Unlock()
				res, e := handler(req.Op, req.Args)
				if e == errDropped {
					return
				}
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message, "details": e.Details}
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

func num(v any) float64 {
	f, _ := v.(float64)
	return f
}

// arboles cuenta las llamadas «tree» al jigd de mentira.
var arboles atomic.Int64

// archivosEnSrc es cuántos archivos dice el jigd de mentira que hay en src.
var archivosEnSrc = func() *atomic.Int64 { n := new(atomic.Int64); n.Store(1); return n }()

type env struct {
	srv     *web.Server
	h       http.Handler
	cookie  *http.Cookie
	service *auth.Service
	q       store.Querier
	pl      *pgxpool.Pool
}

func newEnv(t *testing.T, opts ...func(*config.Config)) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	for _, o := range opts {
		o(&cfg)
	}
	srv, err := web.New(context.Background(), cfg, pool, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	return &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
}

// pool es el pool de la base de pruebas, para preparar datos que las rutas no crean.
func (e *env) pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return e.pl
}

// sessionFor abre una sesión de otra cuenta en este entorno (sin pasar por passkeys).
func (e *env) sessionFor(t *testing.T, userID uuid.UUID) {
	t.Helper()
	tok := "prueba-" + userID.String() + "-sesion"
	sum := sha256.Sum256([]byte(tok))
	if _, err := e.pl.Exec(context.Background(), `INSERT INTO sessions (token_hash, user_id, expires_at, confirmed_at, confirmed_method) VALUES ($1, $2, now() + interval '1 day', now(), 'recuperacion') ON CONFLICT (token_hash) DO NOTHING`, sum[:], userID); err != nil {
		t.Fatal(err)
	}
	e.cookie = &http.Cookie{Name: auth.CookieName, Value: tok}
}

// lectorDeJig da rol de lector en el proyecto «jig»: es privado, y sin verlo se responde 404 antes de mirar ningún permiso.
func (e *env) lectorDeJig(t *testing.T, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &userID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
}

// login crea al dueño en la base y entra con un enlace de recuperación, como si ya hubiera registrado su passkey.
func (e *env) login(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	link, err := e.service.RecoveryLink(ctx, "http://localhost:8080")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.useLink(t, link)
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CookieName {
			e.cookie = c
		}
	}
	if e.cookie == nil {
		t.Fatalf("la recuperación no abrió sesión: %d", rec.Code)
	}
}

func (e *env) get(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// clickGet es un GET hecho con un clic dentro de jighub (htmx lo marca con HX-Boosted).
func (e *env) clickGet(t *testing.T, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.Header.Set("HX-Request", "true")
	r.Header.Set("HX-Boosted", "true")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func body(w *httptest.ResponseRecorder) string {
	return w.Body.String() // w.Result().Body se gasta al leerlo: la segunda lectura salía vacía
}
