package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// «Llevar a una versión» desde la web (internal/web/llevar.go), contra el jigd de juguete de code_edicion_test.go.

// edTroncos es el tronco v1 del juguete: nació de principal@1 y recibe cambios con `graft`.
type edTroncos struct {
	tree    map[string]string // el árbol de la punta de v1
	tip     int
	grafted map[int]int // @N de principal -> @K de v1
	sent    []map[string]any
	pending []any            // aprobaciones que esperan en v1
	decided []map[string]any // los `approve` y `reject` recibidos
	born    int              // si >0, hay un v1.1 nacido de v1@born
	// reverted: si >0, ese @K de v1 se revirtió allí.
	reverted int
}

// conV1 da al juguete un tronco v1 nacido de @1.
func (j *edToy) conV1() *edTroncos {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.troncos = &edTroncos{tree: edClone(j.trees[1]), tip: 1, grafted: map[int]int{}}
	return j.troncos
}

func (j *edToy) serverSaw(tx int) map[string]any {
	out := map[string]any{"batch_size": 1}
	if j.troncos != nil {
		if k, ok := j.troncos.grafted[tx]; ok {
			out["grafted_to"] = []any{map[string]any{"trunk": "v1", "tx": k, "from": tx, "to": tx, "exact": true}}
		}
	}
	return out
}

// troncoOp son `trunks`, `graft` y las aprobaciones de v1 (con j.mu tomado).
func (j *edToy) troncoOp(op string, args map[string]any) (any, *jigd.Error) {
	v1 := j.troncos
	if v1 == nil {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	}
	switch op {
	case "log": // las reversiones de v1
		out := []any{}
		if v1.reverted > 0 {
			out = append(out, map[string]any{"tx": v1.reverted + 1, "kind": map[string]any{"type": "revert", "of": v1.reverted}})
		}
		return map[string]any{"records": out}, nil
	case "trunks":
		list := []any{
			map[string]any{"name": "principal", "state": "abierto", "origin": nil, "tip": j.tip()},
			map[string]any{"name": "v1", "state": "abierto", "purpose": "arreglos de la 1.0", "origin": map[string]any{"trunk": "principal", "tx": 1}, "tip": v1.tip,
				"pending_graft": map[string]any{"to": "principal", "ranges": []any{}, "count": 0}},
		}
		if v1.born > 0 {
			list = append(list, map[string]any{"name": "v1.1", "state": "abierto", "origin": map[string]any{"trunk": "v1", "tx": v1.born}, "tip": 1,
				"pending_graft": map[string]any{"to": "v1", "ranges": []any{}, "count": 0}})
		}
		return map[string]any{"project": "jig", "open": 1, "max": 8, "trunks": list}, nil
	case "approvals":
		if args["trunk"] == "v1" {
			return map[string]any{"approvals": v1.pending}, nil
		}
		return map[string]any{"approvals": []any{}}, nil
	case "approval", "approve", "reject":
		if args["trunk"] != "v1" {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
		}
		for _, x := range v1.pending {
			a := x.(map[string]any)
			if a["id"] != args["id"] {
				continue
			}
			if op != "approval" {
				v1.decided = append(v1.decided, args)
				a["state"] = map[string]string{"approve": "landed", "reject": "rejected"}[op]
				return map[string]any{}, nil
			}
			if args["diff"] == true {
				return map[string]any{"label": map[string]any{"kind": "approval", "id": a["id"]}, "added": 1, "removed": 1, "files": []any{
					map[string]any{"path": "a.go", "op": "modify", "added": 1, "removed": 1, "diff": "@@ -1 +1 @@\n-viejo\n+retenido\n"}}}, nil
			}
			return a, nil
		}
		return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
	}
	source, _ := args["source"].(string)
	n, err := strconv.Atoi(strings.TrimPrefix(source, "principal@"))
	if err != nil || n < 2 || n > j.tip() || args["trunk"] != "v1" {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "graft mal pedido"}
	}
	if k, ok := v1.grafted[n]; ok {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "ya injertado", Details: mustJSON(map[string]any{"reason": "already_grafted", "tx": k})}
	}
	before, after := j.trees[n-1], j.trees[n]
	next, conflicts, changed := edClone(v1.tree), []any{}, false
	for _, c := range j.changes(n) {
		p := c["path"].(string)
		switch {
		case edSame(v1.tree, after, p):
		case !edSame(v1.tree, before, p):
			conflicts = append(conflicts, map[string]any{"path": p, "base_hash": "b", "mine_hash": "m", "theirs_hash": "t", "txs": []int{v1.tip}})
		default:
			changed = true
			if s, ok := after[p]; ok {
				next[p] = s
			} else {
				delete(next, p)
			}
		}
	}
	nothing := len(conflicts) == 0 && !changed
	if args["dry_run"] == true {
		return map[string]any{"dry_run": true, "landed": false, "clean": len(conflicts) == 0, "tip": v1.tip, "conflicts": conflicts, "zones": []string{}, "nothing_to_land": nothing}, nil
	}
	v1.sent = append(v1.sent, args)
	switch {
	case len(conflicts) > 0:
		return nil, &jigd.Error{Code: "Conflict", Message: "choca", Details: mustJSON(map[string]any{"reason": "merge", "tip": v1.tip, "conflicts": conflicts})}
	case nothing:
		return map[string]any{"landed": false, "nothing_to_land": true, "already_in_trunk": true}, nil
	case j.hold:
		motive, _ := args["motive"].(string)
		v1.pending = []any{map[string]any{"id": "A1", "state": "pending", "motive": motive, "agent": args["agent"],
			"provenance_v": 1, "grafted_from": map[string]any{"trunk": "principal", "from": n, "to": n, "squash": false, "exact": true}, "reverts": nil}}
		return map[string]any{"landed": false, "pending": true, "approval": "A1"}, nil
	}
	v1.tip++
	v1.tree, v1.grafted[n] = next, v1.tip
	return map[string]any{"landed": true, "tx": v1.tip, "trunk": "v1"}, nil
}

func (j *edToy) graftsSent() []map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.troncos.sent
}

const (
	carryPageURL = "/equipo/jig/cambio/2/llevar"
	carryToV1    = carryPageURL + "?destino=v1"
)

func carryForm(motive string) url.Values {
	return url.Values{"destino": {"v1"}, "motivo": {motive}, "envio": {"k1"}}
}

func TestLlevarUnCambioAUnaVersion(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conV1()
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.InsertRelease(ctx, store.InsertReleaseParams{ProjectID: p.ID, Trunk: "principal", Tag: "v1.0", Tx: 1, Title: "1.0", Summary: []byte("{}"), State: "published", CreatedBy: "ana"}); err != nil {
		t.Fatal(err)
	}

	// El botón está en los cambios posteriores al primero.
	expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, "Llevar a una versión", carryPageURL)
	if w := e.get(t, "/equipo/jig/cambio/1"); strings.Contains(w.Body.String(), "/llevar") {
		t.Error("@1 no se lleva: no debe tener botón")
	}

	// La lista nombra el tronco y la versión que salió de él; elegirlo ensaya sin escribir.
	expect(t, e.get(t, carryPageURL), 200, "v1", "v1.0", "arreglos de la 1.0", carryToV1)
	expect(t, e.get(t, carryToV1), 200, "entra sin chocar", `name="motivo"`, "Llevar a v1")
	expect(t, e.postForm(t, carryPageURL, carryForm("")), 422, "Escribe por qué se lleva")
	if n := len(toy.graftsSent()); n != 0 {
		t.Fatalf("todavía no se debía pedir nada a jig: %d", n)
	}

	edRedirect(t, e.postForm(t, carryPageURL, carryForm("la 1.0 lo necesita")), "/equipo/jig/cambio/2")
	sent := toy.graftsSent()
	if len(sent) != 1 || sent[0]["source"] != "principal@2" || sent[0]["trunk"] != "v1" || sent[0]["motive"] != "la 1.0 lo necesita" || sent[0]["agent"] != "ana" {
		t.Fatalf("graft mandado a jig: %v", sent)
	}
	expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, "También en", "/equipo/jig/comparar/v1@1..2")

	// Repetirlo no lo aplica otra vez.
	edRedirect(t, e.postForm(t, carryPageURL, carryForm("otra vez")), "/equipo/jig/cambio/2")
	if n := len(toy.graftsSent()); n != 1 {
		t.Fatalf("se aplicó dos veces: %d", n)
	}
	w := e.get(t, carryToV1)
	expect(t, w, 200, "Ya está como")
	if strings.Contains(w.Body.String(), `name="motivo"`) {
		t.Error("si ya está no hay formulario")
	}
	expect(t, e.get(t, carryPageURL+"?destino=v9"), http.StatusNotFound, "No hay un tronco abierto")
}

// Revertido allí, ni la cabecera ni el diálogo lo dan por llevado; vuelto a llevar, sí.
func TestLlevarRevertidoEnElTronco(t *testing.T) {
	e, toy := newEdEnv(t)
	v1 := toy.conV1()
	edRedirect(t, e.postForm(t, carryPageURL, carryForm("la 1.0 lo necesita")), "/equipo/jig/cambio/2")
	toy.mu.Lock()
	v1.reverted = v1.tip
	v1.tip++
	toy.mu.Unlock()

	w := e.get(t, "/equipo/jig/cambio/2")
	expect(t, w, 200, "ya no está allí")
	if strings.Contains(w.Body.String(), "También en") {
		t.Error("revertido en v1, la cabecera no dice que está allí")
	}
	expect(t, e.get(t, carryToV1), 200, "y allí se deshizo. Si lo quieres de nuevo", "--again")
}

// El diálogo sigue la cadena: un tronco nacido de la versión que ya tenía el cambio también lo trae.
func TestLlevarSigueLaCadena(t *testing.T) {
	e, toy := newEdEnv(t)
	v1 := toy.conV1()
	edRedirect(t, e.postForm(t, carryPageURL, carryForm("la 1.0 lo necesita")), "/equipo/jig/cambio/2")
	toy.mu.Lock()
	v1.born = v1.tip
	toy.mu.Unlock()

	expect(t, e.get(t, carryPageURL+"?destino=v1.1"), 200, "Este tronco nació de", "v1@2", "No hay nada que llevar")
}

func TestLlevarUnCambioQueChoca(t *testing.T) {
	e, toy := newEdEnv(t)
	v1 := toy.conV1()
	v1.tree["a.go"] = "package a\n\nfunc A() { otra() }\n"

	expect(t, e.get(t, carryToV1), 200, "Choca con", "a.go", "jig start", "--trunk &#39;v1&#39;", "jig graft principal@2", "jig resolve")
	expect(t, e.postForm(t, carryPageURL, carryForm("hace falta")), http.StatusConflict, "Choca con", "a.go")
}

func TestLlevarUnCambioQueEsperaAprobacion(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conV1()
	toy.retener()

	edRedirect(t, e.postForm(t, carryPageURL, carryForm("hace falta")), carryToV1)
	expect(t, e.get(t, carryToV1), 200, "Ya espera una aprobación", `href="/equipo/jig/aprobaciones"`)
	edRedirect(t, e.postForm(t, carryPageURL, carryForm("hace falta")), carryToV1)
	if n := len(toy.graftsSent()); n != 1 {
		t.Fatalf("quedaron dos esperando: %d", n)
	}
	// Quien lo llevó lo ve en Aprobaciones, con su tronco, pero no lo decide.
	w := e.get(t, "/equipo/jig/aprobaciones")
	expect(t, w, 200, "A1", "v1", "es en parte tuyo", `href="/equipo/jig/aprobaciones/A1/cambios?destino=v1"`)
	if strings.Contains(w.Body.String(), "/aprobaciones/A1/aprobar") {
		t.Error("ofrece aprobar lo propio")
	}
}

// heldInV1 deja esperando en v1 un injerto que llevó otro agente.
func heldInV1(toy *edToy, from int) *edTroncos {
	v1 := toy.conV1()
	v1.pending = []any{map[string]any{"id": "A1", "state": "pending", "agent": "robot", "motive": "arreglo",
		"provenance_v": 1, "grafted_from": map[string]any{"trunk": "principal", "from": from, "to": from}, "reverts": nil}}
	return v1
}

func TestDecidirUnaAprobacionDeOtroTronco(t *testing.T) {
	e, toy := newEdEnv(t)
	v1 := heldInV1(toy, 2) // @2 lo escribió luis

	expect(t, e.get(t, "/equipo/jig/aprobaciones"), 200, `name="destino" value="v1"`, "/aprobaciones/A1/aprobar")
	expect(t, e.get(t, "/equipo/jig/aprobaciones/A1/cambios?destino=v1"), 200, "a.go", "retenido")
	w := e.postForm(t, "/equipo/jig/aprobaciones/A1/aprobar", url.Values{"destino": {"v1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("aprobar: %d %s", w.Code, w.Body)
	}
	if len(v1.decided) != 1 || v1.decided[0]["trunk"] != "v1" || v1.decided[0]["by"] != "ana" {
		t.Fatalf("decisión mandada a jig: %v", v1.decided)
	}
}

// Sin origen conocido, lo decide otra persona sabiendo que no consta, y nunca quien lo mandó.
func TestDecidirLoQueNoConstaDeDondeViene(t *testing.T) {
	for _, c := range []struct {
		agent  string
		decide bool
	}{{"robot", true}, {"ana", false}} {
		e, toy := newEdEnv(t)
		v1 := toy.conV1()
		v1.pending = []any{map[string]any{"id": "A1", "state": "pending", "agent": c.agent, "motive": "arreglo", "provenance_v": 1, "provenance_unknown": true}}

		expect(t, e.get(t, "/equipo/jig/aprobaciones"), 200, "no consta de dónde viene")
		e.postForm(t, "/equipo/jig/aprobaciones/A1/aprobar", url.Values{"destino": {"v1"}})
		if got := len(v1.decided) == 1; got != c.decide {
			t.Errorf("mandado por %s: aprobado %v, quería %v", c.agent, got, c.decide)
		}
	}
}

func TestNoDecideElInjertoDeLoSuyo(t *testing.T) {
	e, toy := newEdEnv(t)
	v1 := heldInV1(toy, 1) // @1 lo escribió ana

	expect(t, e.get(t, "/equipo/jig/aprobaciones"), 200, "es en parte tuyo")
	e.postForm(t, "/equipo/jig/aprobaciones/A1/aprobar", url.Values{"destino": {"v1"}})
	if len(v1.decided) != 0 {
		t.Fatalf("aprobó lo suyo: %v", v1.decided)
	}
}
