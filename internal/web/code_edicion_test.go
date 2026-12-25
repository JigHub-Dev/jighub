package web_test

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Pruebas de «Editar un archivo desde la web» (internal/web/code_edicion.go, docs/CODIGO.md). El jigd de juguete de este archivo es
// con estado: guarda un árbol de archivos por @N y entiende el `land` sin carpeta de P16: recibe los archivos y su `base`, y los une
// sobre la punta, con choque si el tronco ya movió el mismo archivo o si cambió después de `if_unchanged_since` (lo que haría jig).
// Así las pruebas comprueban lo que de verdad llegó al tronco.

// edToy es el jigd de juguete con estado.
type edToy struct {
	mu       sync.Mutex
	trees    []map[string]string // trees[n] es el árbol de @n; trees[0] está vacío
	agents   []string
	motives  []string
	sent     []map[string]any // los `land` recibidos
	exec     map[string]bool  // rutas con el bit de ejecución (modo 0755)
	links    map[string]bool  // rutas que son enlaces simbólicos
	brake    int              // si > 0, `land` frena quitar más de brake archivos sin `allow_mass_delete`
	clobber  bool             // `land` frena reemplazar un archivo que ya existía si su ruta no va en `replace`
	reverts  []map[string]any // los `revert` recibidos, sin contar ensayos (revertir_test.go)
	noRevert bool             // un jigd sin la operación `revert`
	linked   bool             // enlazado por `jig push`: `push_state` da su origen
	reglas   bool             // el `[scan]` del proyecto no se entiende: hay reglas y jighub frena (conReglas)
	v308     bool             // sabe desenlazar: `push_state` trae `unlinked` y hay `push_unlink`
	unlinked bool             // ya desenlazado
	hold     bool             // `land` retiene el cambio en una zona protegida (retener)
	warnings []any            // los avisos con que entra cada `land`
	used     int64            // bytes que `usage` dice que ocupa el proyecto (code_subir_test.go)
	quota    int64            // el tope que puso `project_quota`
	grows    int64            // lo que ocupa de más cada `land`, que así respeta el tope (subida_tope_test.go)
	onLand   func()           // corre dentro de `land`, antes de unir: otra persona entra un cambio justo ahora (lo toma una sola vez)
	onRevert func()           // corre dentro de `revert`, ya con la petición recibida (corte_test.go)
	undone   map[int]int      // @N revertido → el @N que lo revirtió (revertir_test.go)
	revOf    map[int]int      // @N de una reversión → el @N que revirtió
	waiting  []string         // motivos de las reversiones que `revert` retuvo, como las lista `approvals`
	noEntra  int              // el `revert` de este @N falla en la comprobación del proyecto
	troncos  *edTroncos       // un tronco de versión, v1, con `trunks`, `graft` y `approvals` (llevar_test.go)
}

const (
	edA1 = "package a\n\nfunc A() {}\n"
	edA2 = "package a\n\nfunc A() { x() }\nfunc B() {}\n"
	edR1 = "# Hola\n\nUn proyecto.\n"
	edPN = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
)

// newEdToy deja el proyecto en @2: a.go (cambiado por luis en @2), README.md y un logo.png binario.
func newEdToy(t *testing.T) *edToy {
	t.Helper()
	j := &edToy{trees: []map[string]string{{}}, agents: []string{""}, motives: []string{""}}
	t1 := map[string]string{"a.go": edA1, "README.md": edR1, "logo.png": edPN}
	j.push("ana", "crea el paquete", t1)
	t2 := edClone(t1)
	t2["a.go"] = edA2
	j.push("luis", "A llama a x", t2)
	return j
}

func edClone(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// edSame dice si el archivo p es igual (existe y vale lo mismo, o no existe en ninguno) en los dos árboles.
func edSame(a, b map[string]string, p string) bool {
	va, oa := a[p]
	vb, ob := b[p]
	return oa == ob && va == vb
}

func edHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (j *edToy) tip() int { return len(j.trees) - 1 }

// push añade un @N (con j.mu tomado o antes de servir).
func (j *edToy) push(agent, motive string, tree map[string]string) int {
	j.trees = append(j.trees, tree)
	j.agents = append(j.agents, agent)
	j.motives = append(j.motives, motive)
	return j.tip()
}

// cambio entra un cambio de otra persona sobre la punta: path con content, o borrado (con j.mu tomado).
func (j *edToy) cambio(agent, motive, path, content string, del bool) {
	next := edClone(j.trees[j.tip()])
	if del {
		delete(next, path)
	} else {
		next[path] = content
	}
	j.push(agent, motive, next)
}

// externo es cambio desde una prueba: otra persona entra un @N mientras la persona edita.
func (j *edToy) externo(agent, motive, path, content string, del bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.cambio(agent, motive, path, content, del)
}

// scanRoto es un `[scan]` que jig no pudo leer: es cuando jighub frena todo sin nada escrito que mirar (reglaclaves).
var scanRoto = map[string]any{"error": "jig.toml: [scan] no se entiende"}

func (j *edToy) conReglas() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.reglas = true
}

// retener hace que el próximo `land` quede esperando una aprobación; alAunir deja una acción para el próximo `land` (se toma una vez).
func (j *edToy) retener() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.hold = true
}

func (j *edToy) alAunir(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.onLand = f
}

func (j *edToy) tipN() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.tip()
}

func (j *edToy) file(tx int, p string) (string, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if tx < 0 || tx > j.tip() {
		return "", false
	}
	s, ok := j.trees[tx][p]
	return s, ok
}

// lands es cuántos `land` llegaron a jig.
func (j *edToy) lands() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.sent)
}

func (j *edToy) landArg(i int, k string) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if i >= len(j.sent) {
		return ""
	}
	s, _ := j.sent[i][k].(string)
	return s
}

// changes son los archivos que cambió @tx respecto a @tx-1.
func (j *edToy) changes(tx int) []map[string]any { return edBetween(j.trees[tx-1], j.trees[tx]) }

// edBetween es lo que cambia de un árbol a otro.
func edBetween(old, cur map[string]string) []map[string]any {
	seen := map[string]bool{}
	var paths []string
	for _, m := range []map[string]string{old, cur} {
		for p := range m {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	sort.Strings(paths)
	out := []map[string]any{}
	for _, p := range paths {
		if edSame(old, cur, p) {
			continue
		}
		op := "modify"
		if _, had := old[p]; !had {
			op = "add"
		} else if _, has := cur[p]; !has {
			op = "delete"
		}
		out = append(out, map[string]any{"op": op, "path": p, "size": len(cur[p])})
	}
	return out
}

func (j *edToy) rec(tx int) map[string]any {
	out := map[string]any{"tx": tx, "parent": tx - 1, "agent": j.agents[tx], "kind": map[string]any{"type": "land"}, "files": len(j.changes(tx)), "folder": "f",
		"motive": j.motives[tx], "task": "tarea " + strconv.Itoa(tx), "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*60000}
	if of, ok := j.revOf[tx]; ok {
		out["kind"] = map[string]any{"type": "revert", "of": of}
	}
	if by, ok := j.undone[tx]; ok {
		out["reverted_by"] = by
	}
	return out
}

// lastTx es el último @N (hasta tx) que tocó la ruta.
func (j *edToy) lastTx(p string, tx int) int {
	for n := tx; n >= 1; n-- {
		if !edSame(j.trees[n-1], j.trees[n], p) {
			return n
		}
	}
	return 0
}

func (j *edToy) handle(op string, args map[string]any) (any, *jigd.Error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	tip := j.tip()
	txArg := int(num(args["tx"]))
	switch op {
	case "ping":
		caps := []string{jigd.CapLandFilesBase, jigd.CapHistoryPush}
		if !j.noRevert {
			caps = append(caps, jigd.CapRevert)
		}
		return map[string]any{"ok": true, "capabilities": caps}, nil
	case "projects":
		return map[string]any{"projects": []string{"jig"}}, nil
	case "push_state":
		out := map[string]any{"linked_origin": nil}
		if j.linked {
			out["linked_origin"] = "otro"
		}
		if j.v308 {
			out["unlinked"] = j.unlinked
		}
		return out, nil
	case "push_unlink":
		if !j.v308 || !j.linked || args["confirm"] != args["project"] {
			return nil, &jigd.Error{Code: "Conflict", Message: "no"}
		}
		j.unlinked = true
		return map[string]any{"project": "jig", "unlinked": true}, nil
	case "project_info":
		if j.reglas {
			return map[string]any{"project": "jig", "scan": scanRoto}, nil
		}
		if j.v308 {
			return map[string]any{"project": "jig"}, nil
		}
	case "approval_policy": // sin zonas: nada que avisar
		return map[string]any{"project": "jig", "enabled": false, "zones": []any{}}, nil
	case "usage":
		res := map[string]any{"project": "jig", "bytes": j.used, "changes": tip, "quota_bytes": nil}
		if j.quota > 0 {
			res["quota_bytes"] = j.quota
		}
		return res, nil
	case "project_quota":
		j.quota = int64(num(args["quota_bytes"]))
		return map[string]any{}, nil
	case "folders":
		return map[string]any{"project": "jig", "tip": tip, "folders": []any{},
			"trunk": map[string]any{"tip": tip, "green": tip, "green_full": tip, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": 0, "verifying": false}}, nil
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": tip, "reverts": []any{}}, nil
	case "log":
		if args["trunk"] == "v1" && args["kind"] == "revert" && j.troncos != nil {
			return j.troncoOp(op, args)
		}
		from, to, limit := int(num(args["from"])), int(num(args["to"])), int(num(args["limit"]))
		out := []map[string]any{}
		for n := tip; n >= 1; n-- {
			if (to == 0 || n <= to) && n >= from && len(out) < limit {
				out = append(out, j.rec(n))
			}
		}
		return map[string]any{"project": "jig", "tip": tip, "records": out}, nil
	case "show":
		if txArg < 1 || txArg > tip {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
		}
		r := j.rec(txArg)
		return map[string]any{"tx": txArg, "parent": txArg - 1, "agent": r["agent"], "kind": r["kind"], "motive": r["motive"], "task": r["task"], "folder": "f",
			"time_unix_ms": r["time_unix_ms"], "files": r["files"], "links": map[string]any{"in": []any{}, "out": []any{}},
			"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": j.serverSaw(txArg), "changes": j.changes(txArg)}, nil
	case "git_index":
		return map[string]any{"project": "jig", "from": 1, "to": tip, "tip": tip, "exported_up_to": 0, "more": false, "entries": []any{}}, nil
	case "cat":
		tx := txArg
		if tx == 0 {
			tx = tip
		}
		if tx < 1 || tx > tip {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe @" + strconv.Itoa(tx)}
		}
		path, _ := args["path"].(string)
		tree := j.trees[tx]
		if path == "" || path == "." {
			return map[string]any{"tx": tx, "path": path, "kind": "dir"}, nil
		}
		content, ok := tree[path]
		if !ok {
			for p := range tree {
				if strings.HasPrefix(p, path+"/") {
					return map[string]any{"tx": tx, "path": path, "kind": "dir"}, nil
				}
			}
			parts := strings.Split(path, "/")
			for i := 1; i < len(parts); i++ {
				if _, isFile := tree[strings.Join(parts[:i], "/")]; isFile {
					return nil, &jigd.Error{Code: "InvalidArgument", Message: strings.Join(parts[:i], "/") + " es un archivo"}
				}
			}
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
		}
		info := map[string]any{"tx": tx, "path": path, "kind": "file", "size": len(content), "hash": "h" + strconv.Itoa(tx) + path, "mode": j.mode(path)}
		if args["inline"] == true {
			raw := []byte(content)
			off, ln := int(num(args["offset"])), int(num(args["length"]))
			off = min(off, len(raw))
			end := min(off+ln, len(raw))
			chunk := raw[off:end]
			if utf8.Valid(raw) && !strings.Contains(content, "\x00") {
				info["content"], info["encoding"] = string(chunk), "utf8"
			} else {
				info["content_base64"], info["encoding"] = base64.StdEncoding.EncodeToString(chunk), "base64"
			}
			info["offset"], info["length"], info["eof"] = off, len(chunk), end == len(raw)
		}
		return info, nil
	case "tree":
		tx := txArg
		if tx == 0 {
			tx = tip
		}
		if tx < 1 || tx > tip {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe @" + strconv.Itoa(tx)}
		}
		dir, _ := args["path"].(string)
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		var names []string
		kinds, sizes, files, last := map[string]string{}, map[string]int{}, map[string]int{}, map[string]int{}
		for p, c := range j.trees[tx] {
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			name, _, nested := strings.Cut(p[len(prefix):], "/")
			if _, seen := kinds[name]; !seen {
				names = append(names, name)
			}
			if nested {
				kinds[name] = "dir"
				files[name]++
			} else {
				kinds[name], sizes[name] = "file", len(c)
				if j.links[p] {
					kinds[name] = "symlink"
				}
			}
			last[name] = max(last[name], j.lastTx(p, tx))
		}
		if len(names) == 0 && dir != "" {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + dir}
		}
		sort.Strings(names)
		entries := []map[string]any{}
		for _, n := range names {
			entries = append(entries, map[string]any{"name": n, "path": prefix + n, "kind": kinds[n], "size": sizes[n], "mode": j.mode(prefix + n), "hash": edHash(j.trees[tx][prefix+n]), "last_tx": last[n], "files": files[n]})
		}
		return map[string]any{"project": "jig", "tx": tx, "path": dir, "entries": entries}, nil
	case "blame":
		tx := txArg
		if tx == 0 {
			tx = tip
		}
		path, _ := args["path"].(string)
		if args["follow_renames"] != true {
			return nil, &jigd.Error{Code: "InvalidArgument", Message: "falta follow_renames"}
		}
		if tx < 1 || tx > tip {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
		}
		content, ok := j.trees[tx][path]
		if !ok {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
		}
		lines := strings.Count(content, "\n")
		n := j.lastTx(path, tx)
		ranges := []map[string]any{}
		if lines > 0 && n > 0 {
			ranges = append(ranges, map[string]any{"from": 1, "to": lines, "tx": n, "agent": j.agents[n], "motive": j.motives[n], "task": "t", "time_unix_ms": 1797865682778 + int64(n)*60000})
		}
		return map[string]any{"project": "jig", "path": path, "tx": tx, "content_hash": "x", "lines": lines, "ranges": ranges, "truncated": false, "follow_renames": true, "renamed_from": []string{}}, nil
	case "land":
		return j.land(args)
	case "revert":
		return j.revert(args)
	case "trunks", "graft":
		return j.troncoOp(op, args)
	case "approvals":
		if j.troncos != nil {
			return j.troncoOp(op, args)
		}
		list := []any{}
		for i, m := range j.waiting {
			list = append(list, map[string]any{"id": "A" + strconv.Itoa(i+1), "state": "pending", "motive": m})
		}
		return map[string]any{"approvals": list}, nil
	case "approval", "approve", "reject":
		return j.troncoOp(op, args)
	case "diff":
		return j.diffStat(args)
	}
	return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
}

// land es el `land` con los archivos en la petición (con j.mu tomado).
func (j *edToy) land(args map[string]any) (any, *jigd.Error) {
	ref := func(v any) int {
		s, _ := v.(string)
		n, _ := strconv.Atoi(strings.TrimPrefix(s, "@"))
		return n
	}
	base, since := ref(args["base"]), ref(args["if_unchanged_since"])
	files, _ := args["files"].([]any)
	if _, folder := args["folder"]; folder || base < 1 || base > j.tip() || len(files) == 0 {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: fmt.Sprintf("land mal pedido: %v", args)}
	}
	if j.grows > 0 && j.quota > 0 && j.used+j.grows > j.quota {
		return nil, &jigd.Error{Code: "QuotaExceeded", Message: "pasa del tope", Details: json.RawMessage(fmt.Sprintf(`{"used_bytes":%d,"quota_bytes":%d}`, j.used, j.quota))}
	}
	j.used += j.grows
	j.sent = append(j.sent, args)
	if f := j.onLand; f != nil {
		j.onLand = nil
		f()
	}
	baseTree, cur := j.trees[base], j.trees[j.tip()]
	next := edClone(cur)
	deletes := 0
	for _, one := range files {
		if one.(map[string]any)["delete"] == true {
			deletes++
		}
	}
	if j.brake > 0 && deletes > j.brake && args["allow_mass_delete"] != true {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "borrado masivo", Details: json.RawMessage(fmt.Sprintf(`{"reason":"mass_delete","deleted":%d,"lost":%d,"base_files":%d}`, deletes, deletes, len(cur)))}
	}
	replaced, _ := args["replace"].([]any)
	for _, one := range files {
		file := one.(map[string]any)
		p, _ := file["path"].(string)
		if _, had := baseTree[p]; j.clobber && args["clobber_guard"] == true && had && file["delete"] != true && !slices.Contains(replaced, any(p)) {
			return nil, &jigd.Error{Code: "Clobber", Message: "parece una pisada", Details: json.RawMessage(fmt.Sprintf(`{"reason":"likely_clobber","files":[{"path":%q,"removed":120,"total":130,"kept_percent":7}]}`, p))}
		}
	}
	for _, one := range files {
		file := one.(map[string]any)
		p, _ := file["path"].(string)
		if since > 0 && !edSame(j.trees[since], cur, p) {
			return nil, &jigd.Error{Code: "Conflict", Message: p + " cambió después de @" + strconv.Itoa(since)}
		}
		if file["delete"] == true {
			if _, has := baseTree[p]; !has {
				return nil, &jigd.Error{Code: "NotFound", Message: "no hay archivo " + p + " que borrar"}
			}
			delete(next, p)
		} else if text, ok := file["content"].(string); ok {
			next[p] = text
		} else {
			raw, _ := base64.StdEncoding.DecodeString(file["content_base64"].(string))
			next[p] = string(raw)
		}
		if !edSame(cur, baseTree, p) && !edSame(cur, next, p) {
			return nil, &jigd.Error{Code: "Conflict", Message: "el tronco cambió " + p}
		}
	}
	modeChanged := slices.ContainsFunc(files, func(one any) bool { // cambiar solo el permiso de ejecución también entra
		f := one.(map[string]any)
		x, sent := f["executable"].(bool)
		p, _ := f["path"].(string)
		return sent && f["delete"] != true && x != j.exec[p]
	})
	if maps.Equal(cur, next) && !modeChanged {
		return map[string]any{"landed": false, "nothing_to_land": true}, nil
	}
	if j.hold {
		return map[string]any{"landed": false, "pending": true, "approval": "A1"}, nil
	}
	agent, _ := args["agent"].(string)
	motive, _ := args["motive"].(string)
	tx := j.push(agent, motive, next)
	return map[string]any{"landed": true, "tx": tx, "parent": tx - 1, "warnings": j.warnings}, nil
}

func (j *edToy) mode(p string) string {
	if j.exec[p] {
		return "0755"
	}
	return "0644"
}

// client sirve el juguete en un socket Unix y devuelve el cliente de jighub.
func (j *edToy) client(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "ed")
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
				res, e := j.handle(req.Op, req.Args)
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

// newEdEnv arranca jighub contra el juguete y entra como ana, dueña de la organización (puede entrar cambios al tronco).
// antes prepara la base antes de montar el servidor, que guarda un rato lo que lee de ella.
func newEdEnv(t *testing.T, antes ...func(*pgxpool.Pool)) (*env, *edToy) {
	t.Helper()
	pool := dbtest.Pool(t)
	for _, f := range antes {
		f(pool)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	toy := newEdToy(t)
	srv, err := web.New(context.Background(), cfg, pool, toy.client(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return e, toy
}

// edForm es el formulario del editor tal como lo manda el navegador: base y hash son los de la página con que se abrió.
func edForm(accion string, base int, hash, orig, ruta, contenido, motivo string) url.Values {
	return url.Values{"accion": {accion}, "base": {strconv.Itoa(base)}, "hash": {hash}, "ruta_orig": {orig}, "ruta": {ruta}, "eol": {"lf"}, "contenido": {contenido}, "motivo": {motivo}}
}

// edDelForm es el formulario de confirmar un borrado; la huella es la que trae la página (gesHuella).
func edDelForm(base int, huella, orig, motivo string) url.Values {
	return url.Values{"base": {strconv.Itoa(base)}, "huella": {huella}, "ruta_orig": {orig}, "motivo": {motivo}}
}

func edRedirect(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
		t.Fatalf("se esperaba 303 a %s y fue %d a %q: %.300s", want, w.Code, w.Header().Get("Location"), body(w))
	}
}

func edNoCambio(t *testing.T, toy *edToy, tip int) {
	t.Helper()
	if got := toy.tipN(); got != tip {
		t.Errorf("el tronco debía seguir en @%d y va en @%d", tip, got)
	}
}

// El editor sabe qué carpetas no tienen `.editorconfig` y la isla no las pide.
func TestEdicionNoPideEditorconfigQueNoExiste(t *testing.T) {
	e, _ := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/editar/a.go"), 200, `data-sin-editorconfig="[&#34;&#34;]"`)
}

func TestEdicionGuardaEnElTronco(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)

	// El editor abre el archivo de la punta con lo que necesita para guardar.
	expect(t, e.get(t, "/equipo/jig/editar/a.go"), 200, "Editar a.go", "Guardar en el tronco", "Ver cambios",
		`name="base" value="2"`, `name="hash" value="`+h2+`"`, `name="ruta_orig" value="a.go"`, "func B() {}")

	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"

	// Ver cambios no escribe nada.
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("cambios", 2, h2, "a.go", "a.go", nuevo, "")), 200,
		"Cambios contra @2", "+func B() { y() }", "-func B() {}", "ed-add", "ed-del")
	if n := toy.lands(); n != 0 {
		t.Errorf("la vista previa no debe llamar a land: %d", n)
	}

	// Sin motivo no se guarda.
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", nuevo, "")), 422, "Escribe el motivo del cambio")
	// Sin cambios tampoco.
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", edA2, "nada")), 422, "No cambiaste nada")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Fatalf("un guardado rechazado no debe llegar a jig: %d land", n)
	}

	// Guardar entra al tronco como @3, a nombre de ana, con el motivo y las notas.
	f := edForm("guardar", 2, h2, "a.go", "a.go", nuevo, "B llama a y")
	f.Set("notas", "Para probar el editor.")
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", f), "/equipo/jig/cambio/3")
	// La página a la que manda ya conoce la punta nueva, aunque el estado se hubiera guardado hace un instante.
	if w := e.get(t, "/equipo/jig/cambio/3"); strings.Contains(w.Body.String(), "todavía no existe") {
		t.Errorf("/cambio/3 recién guardado: %d", w.Code)
	}
	if got, _ := toy.file(3, "a.go"); got != nuevo {
		t.Errorf("a.go en @3: %q", got)
	}
	if got, _ := toy.file(3, "README.md"); got != edR1 {
		t.Errorf("lo demás no debe cambiar: README.md %q", got)
	}
	if n := toy.lands(); n != 1 {
		t.Errorf("land: %d, se esperaba 1", n)
	}
	if toy.landArg(0, "base") != "@2" || toy.landArg(0, "if_unchanged_since") != "@2" {
		t.Errorf("base del land: %q, condición %q", toy.landArg(0, "base"), toy.landArg(0, "if_unchanged_since"))
	}
	if got := toy.landArg(0, "task"); got != "Editar a.go desde la web" {
		t.Errorf("tarea de jig: %q", got)
	}
	if toy.landArg(0, "agent") != "ana" || toy.landArg(0, "human") != "ana" {
		t.Errorf("el cambio debe constar a nombre de ana: %q %q", toy.landArg(0, "agent"), toy.landArg(0, "human"))
	}
	if toy.landArg(0, "motive") != "B llama a y" {
		t.Errorf("motivo en jig: %q", toy.landArg(0, "motive"))
	}
	if n := toy.landArg(0, "notes"); !strings.Contains(n, "Para probar el editor.") || !strings.Contains(n, "Hecho desde el editor web de jighub.") {
		t.Errorf("notas en jig: %q", n)
	}
	if toy.agents3() != "ana" {
		t.Errorf("el @3 lo firma %q, no ana", toy.agents3())
	}
}

// agents3 es quién firmó el @3.
func (j *edToy) agents3() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.agents) < 4 {
		return ""
	}
	return j.agents[3]
}

func TestEdicionSinPermisoProponeEnVezDeEntrar(t *testing.T) {
	e, toy := newEdEnv(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// En un proyecto público cualquier cuenta con sesión puede proponer, pero solo quien contribuye entra cambios.
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	fuera := e.addUser(t, "fuera", "", false)
	e.sessionFor(t, fuera.ID)

	h2 := edHash(edA2)
	expect(t, e.get(t, "/equipo/jig/editar/a.go"), 200, "Proponer el cambio", "Título de la propuesta", "se crea una propuesta")

	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", nuevo, "")), 422, "Escribe el título de la propuesta")
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", nuevo, "B llama a y")), "/equipo/jig/propuestas/1")

	// El tronco no se toca: no hubo ni una carpeta de trabajo.
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("una propuesta no debe llamar a land: %d", n)
	}
}

// Quien puede entrar al tronco puede elegir proponer: no se llama a land y sale la propuesta, aunque el tronco haya avanzado.
func TestEdicionPudiendoEntrarSePuedeProponer(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)
	expect(t, e.get(t, "/equipo/jig/editar/a.go"), 200, "Guardar en el tronco", `name="accion" value="proponer"`)
	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("proponer", 2, h2, "a.go", "a.go", nuevo, "")), 422, "Escribe el motivo del cambio")
	toy.externo("bea", "B llama a z", "a.go", "package a\n\nfunc A() { x() }\nfunc B() { z() }\n", false)
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("proponer", 2, h2, "a.go", "a.go", nuevo, "B llama a y")), "/equipo/jig/propuestas/1")
	edNoCambio(t, toy, 3)
	if n := toy.lands(); n != 0 {
		t.Errorf("proponer no debe llamar a land: %d", n)
	}
}

// Eliminar y restaurar ofrecen lo mismo: proponer aunque se pueda entrar.
func TestEliminarSePuedeProponer(t *testing.T) {
	e, toy := newEdEnv(t)
	h := gesAbrir(t, e, "/equipo/jig/eliminar/logo.png", "Eliminar el archivo", "Proponer para revisión")
	f := edDelForm(2, h, "logo.png", "ya no se usa")
	f.Set("accion", "proponer")
	edRedirect(t, e.postForm(t, "/equipo/jig/eliminar", f), "/equipo/jig/propuestas/1")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("proponer no debe llamar a land: %d", n)
	}
}

func TestEdicionChoqueConElTroncoNoSobrescribe(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)
	expect(t, e.get(t, "/equipo/jig/editar/a.go"), 200, `name="base" value="2"`)

	// Mientras ana edita, bea cambia la misma línea y entra @3.
	bea := "package a\n\nfunc A() { x() }\nfunc B() { z() }\n"
	toy.externo("bea", "B llama a z", "a.go", bea, false)

	mio := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", mio, "B llama a y")), 409,
		"El tronco cambió este archivo mientras lo editabas", "No se guardó nada", "no pude combinarlos",
		`name="base" value="3"`, `name="hash" value="`+edHash(bea)+`"`, "func B() { y() }", "func B() { z() }")
	edNoCambio(t, toy, 3)
	if n := toy.lands(); n != 0 {
		t.Fatalf("un choque detectado antes no debe llegar a jig: %d land", n)
	}

	// Con la página del choque, ana revisa y vuelve a guardar sobre @3.
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 3, edHash(bea), "a.go", "a.go", mio, "B llama a y")), "/equipo/jig/cambio/4")
	if got, _ := toy.file(4, "a.go"); got != mio {
		t.Errorf("a.go en @4: %q", got)
	}
}

func TestEdicionArchivoEliminadoMientrasTanto(t *testing.T) {
	e, toy := newEdEnv(t)
	hr := edHash(edR1)
	toy.externo("bea", "quita el README", "README.md", "", true)

	nuevo := edR1 + "Más texto.\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, hr, "README.md", "README.md", nuevo, "amplía el README")), 409,
		"El archivo ya no está en el tronco", "Alguien lo eliminó o lo movió")
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar a jig: %d land", n)
	}

	// Tras el aviso el formulario vuelve a crear el archivo (sin huella ni ruta de origen).
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 3, "", "", "README.md", nuevo, "vuelve el README")), "/equipo/jig/cambio/4")
	if got, _ := toy.file(4, "README.md"); got != nuevo {
		t.Errorf("README.md en @4: %q", got)
	}
}

func TestEdicionChoqueJustoAntesDelLand(t *testing.T) {
	e, toy := newEdEnv(t)
	h2 := edHash(edA2)
	// La comprobación pasa y, entre `start` y `land`, bea entra otro cambio al mismo archivo: jig contesta Conflict.
	bea := "package a\n\nfunc A() { x() }\nfunc B() { z() }\n"
	toy.alAunir(func() { toy.cambio("bea", "B llama a z", "a.go", bea, false) })

	mio := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, h2, "a.go", "a.go", mio, "B llama a y")), 409,
		"El tronco cambió este archivo mientras lo editabas", `name="base" value="3"`)
	edNoCambio(t, toy, 3)
	if got, _ := toy.file(3, "a.go"); got != bea {
		t.Errorf("el cambio de bea debe quedar intacto: %q", got)
	}
	if n := toy.lands(); n != 1 {
		t.Errorf("el choque de jig llega de un solo land: %d", n)
	}
}

func TestEdicionZonaProtegidaRetieneElCambio(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.retener()
	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, edHash(edA2), "a.go", "a.go", nuevo, "B llama a y")), 200,
		"El cambio espera una aprobación", "(A1)", "zona protegida")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 1 {
		t.Errorf("land: %d", n)
	}
}

func TestEdicionCreaArchivosNuevos(t *testing.T) {
	e, toy := newEdEnv(t)

	// El formulario de «Crear archivo» desde una carpeta trae la ruta empezada.
	expect(t, e.get(t, "/equipo/jig/crear/docs"), 200, "Crear un archivo", `name="ruta" value="docs/"`)

	// Rutas que no valen y rutas ocupadas se rechazan sin tocar jig.
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", "../fuera.md", "x\n", "m")), 422, "«..»")
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", "/abs.md", "x\n", "m")), 422, "relativa al proyecto")
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", "a.go", "x\n", "m")), 409, "Ya existe a.go en el tronco")
	expect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", "a.go/x.md", "x\n", "m")), 409, "es un archivo, no una carpeta")
	if n := toy.lands(); n != 0 {
		t.Fatalf("ninguna de esas debe llegar a jig: %d land", n)
	}

	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, "", "", "docs/guia.md", "# Guía\n", "Añade la guía")), "/equipo/jig/cambio/3")
	if got, ok := toy.file(3, "docs/guia.md"); !ok || got != "# Guía\n" {
		t.Errorf("docs/guia.md en @3: %q %v", got, ok)
	}
	if got := toy.landArg(0, "task"); got != "Crear docs/guia.md desde la web" {
		t.Errorf("tarea de jig: %q", got)
	}
}

func TestEdicionRenombraYMueve(t *testing.T) {
	e, toy := newEdEnv(t)
	hr := edHash(edR1)
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, hr, "README.md", "docs/LEEME.md", edR1, "mueve el README")), "/equipo/jig/cambio/3")
	if _, ok := toy.file(3, "README.md"); ok {
		t.Error("README.md debe desaparecer del tronco")
	}
	if got, ok := toy.file(3, "docs/LEEME.md"); !ok || got != edR1 {
		t.Errorf("docs/LEEME.md en @3: %q %v", got, ok)
	}
	if got := toy.landArg(0, "task"); got != "Renombrar README.md a docs/LEEME.md desde la web" {
		t.Errorf("tarea de jig: %q", got)
	}
}

func TestEdicionRechazaBinarios(t *testing.T) {
	e, toy := newEdEnv(t)

	// Abrir un binario en el editor se niega con el motivo.
	expect(t, e.get(t, "/equipo/jig/editar/logo.png"), 422, "No se puede editar como texto", "binario")

	// Guardar texto con bytes nulos también: lo para antes la capa que no deja entrar lo que no es texto (400).
	f := edForm("guardar", 2, edHash(edA2), "a.go", "a.go", "package a\x00\n", "m")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), 400, "binario")
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("no debe llegar a jig: %d land", n)
	}
}

func TestEdicionExigeElOrigenDeLaPagina(t *testing.T) {
	e, toy := newEdEnv(t)
	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	envios := map[string]url.Values{
		"/equipo/jig/editar":   edForm("guardar", 2, edHash(edA2), "a.go", "a.go", nuevo, "B llama a y"),
		"/equipo/jig/eliminar": edDelForm(2, edHash(edR1), "README.md", "fuera"),
		"/equipo/jig/mover":    edDelForm(2, edHash(edR1), "README.md", "fuera"),
	}
	ataques := []struct {
		nombre string
		hdr    map[string]string
	}{
		{"sin Origin", nil},
		{"Origin ajeno", map[string]string{"Origin": "https://evil.example"}},
		{"Origin null", map[string]string{"Origin": "null"}},
		{"Sec-Fetch-Site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}},
	}
	for path, form := range envios {
		for _, a := range ataques {
			r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for k, v := range a.hdr {
				r.Header.Set(k, v)
			}
			r.AddCookie(e.cookie) // el navegador de la víctima la adjuntaría
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden || !strings.Contains(body(w), "origen no permitido") {
				t.Errorf("POST %s %s: %d, se esperaba 403 «origen no permitido»", path, a.nombre, w.Code)
			}
		}
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("un envío de otro origen no debe llegar a jig: %d", n)
	}
}

func TestEdicionSinSesionNoAbreNiGuarda(t *testing.T) {
	e, toy := newEdEnv(t)
	e.cookie = nil
	for _, p := range []string{"/equipo/jig/editar/a.go", "/equipo/jig/crear/", "/equipo/jig/eliminar/a.go"} {
		w := e.get(t, p)
		if w.Code == http.StatusOK || strings.Contains(body(w), "Guardar en el tronco") {
			t.Errorf("GET %s sin sesión: %d", p, w.Code)
		}
	}
	nuevo := "package a\n\nfunc A() { x() }\nfunc B() { y() }\n"
	if w := e.postForm(t, "/equipo/jig/editar", edForm("guardar", 2, edHash(edA2), "a.go", "a.go", nuevo, "m")); w.Code == http.StatusOK || w.Code == http.StatusSeeOther && strings.Contains(w.Header().Get("Location"), "/cambio/") {
		t.Errorf("POST sin sesión: %d %q", w.Code, w.Header().Get("Location"))
	}
	edNoCambio(t, toy, 2)
	if n := toy.lands(); n != 0 {
		t.Errorf("sin sesión no debe llegar nada a jig: %d", n)
	}
}

func TestEdicionBotonesEnLaVistaDeCodigo(t *testing.T) {
	e, _ := newEdEnv(t)

	// En la punta, el archivo ofrece Editar y Eliminar y la carpeta ofrece Crear archivo.
	expect(t, e.get(t, "/equipo/jig/archivo/a.go"), 200, `href="/equipo/jig/editar/a.go"`, `href="/equipo/jig/eliminar/a.go"`)
	expect(t, e.get(t, "/equipo/jig/arbol/"), 200, `href="/equipo/jig/crear/"`)

	// En un @N antiguo no se edita: se manda a la punta.
	b := expect(t, e.get(t, "/equipo/jig/archivo/@1/a.go"), 200, "abre la punta")
	if strings.Contains(b, `href="/equipo/jig/editar/a.go"`) {
		t.Error("en @1 no debe haber botón de editar")
	}
}

// jig frena una probable pisada: el editor pide marcar la casilla y solo entonces entra.
func TestEdicionPisadaPideConfirmar(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.clobber = true
	f := edForm("guardar", 2, edHash(edA2), "a.go", "a.go", "package a\n", "vaciar")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), 409, `name="reemplazar" value="a.go"`, "quita 120 de 130 líneas")
	edNoCambio(t, toy, 2)
	f.Set("reemplazar", "a.go")
	edRedirect(t, e.postForm(t, "/equipo/jig/editar", f), "/equipo/jig/cambio/3")
}
