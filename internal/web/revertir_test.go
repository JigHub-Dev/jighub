package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// Revertir un cambio desde la web (internal/web/revertir.go), contra el jigd de juguete de code_edicion_test.go.

// revert es el `revert` del juguete (con j.mu tomado): cada ruta que tocó @tx vuelve a como estaba antes si nadie la movió después,
// se queda si ya está así y, si no, choca y no entra nada.
func (j *edToy) revert(args map[string]any) (any, *jigd.Error) {
	tx := int(num(args["tx"]))
	if tx < 2 || tx > j.tip() {
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "no se puede revertir @" + strconv.Itoa(tx)}
	}
	before, after, cur := j.trees[tx-1], j.trees[tx], j.trees[j.tip()]
	next, conflicts := edClone(cur), []any{}
	for _, c := range j.changes(tx) {
		p := c["path"].(string)
		switch {
		case edSame(cur, before, p):
		case !edSame(cur, after, p):
			later := []int{}
			for n := tx + 1; n <= j.tip(); n++ {
				if !edSame(j.trees[n-1], j.trees[n], p) {
					later = append(later, n)
				}
			}
			conflicts = append(conflicts, map[string]any{"path": p, "base_hash": "b", "mine_hash": "m", "theirs_hash": "t", "txs": later})
		default:
			if v, ok := before[p]; ok {
				next[p] = v
			} else {
				delete(next, p)
			}
		}
	}
	nothing := len(conflicts) == 0 && len(j.changes(tx)) > 0 && edEqual(cur, next)
	gone := 0
	for path := range cur {
		if _, stays := next[path]; !stays {
			gone++
		}
	}
	if j.brake > 0 && gone > j.brake && args["allow_mass_delete"] != true { // como jig, también en el ensayo
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "borrado masivo", Details: mustJSON(map[string]any{"reason": "mass_delete", "deleted": gone, "lost": gone, "base_files": len(cur)})}
	}
	if args["dry_run"] == true {
		mine, later := map[string]bool{}, []any{}
		for _, c := range j.changes(tx) {
			mine[c["path"].(string)] = true
		}
		for n := tx + 1; n <= j.tip(); n++ {
			paths := []string{}
			for _, c := range j.changes(n) {
				if p := c["path"].(string); mine[p] {
					paths = append(paths, p)
				}
			}
			if len(paths) > 0 {
				later = append(later, map[string]any{"tx": n, "agent": j.agents[n], "motive": j.motives[n], "task": "t", "paths": paths})
			}
		}
		return map[string]any{"dry_run": true, "landed": false, "clean": len(conflicts) == 0, "tip": j.tip(), "conflicts": conflicts, "zones": []string{}, "nothing_to_land": nothing,
			"files": j.changes(tx), "later": later}, nil
	}
	j.reverts = append(j.reverts, args)
	if j.noEntra == tx {
		return nil, &jigd.Error{Code: "CheckFailed", Message: "la comprobación falló"}
	}
	if f := j.onRevert; f != nil {
		j.onRevert = nil
		f()
	}
	switch {
	case len(conflicts) > 0:
		return nil, &jigd.Error{Code: "Conflict", Message: "choca", Details: mustJSON(map[string]any{"reason": "merge", "tip": j.tip(), "conflicts": conflicts})}
	case nothing:
		return map[string]any{"landed": false, "nothing_to_land": true}, nil
	case j.hold:
		m, _ := args["motive"].(string)
		j.waiting = append(j.waiting, m+" (revierte @"+strconv.Itoa(tx)+")")
		return map[string]any{"landed": false, "pending": true, "approval": "A1"}, nil
	}
	agent, _ := args["agent"].(string)
	motive, _ := args["motive"].(string)
	n := j.push(agent, motive+" (revierte @"+strconv.Itoa(tx)+")", next)
	if j.undone == nil {
		j.undone, j.revOf = map[int]int{}, map[int]int{}
	}
	j.revOf[n] = tx
	if _, again := j.undone[tx]; !again {
		j.undone[tx] = n
	}
	return map[string]any{"landed": true, "tx": n, "reverts": tx}, nil
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func edEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for p := range a {
		if !edSame(a, b, p) {
			return false
		}
	}
	return true
}

// diffStat es el `diff` con `stat` de un @N (con j.mu tomado).
func (j *edToy) diffStat(args map[string]any) (any, *jigd.Error) {
	tx := int(num(args["tx"]))
	from := tx - 1
	if spec, ok := args["tx"].(string); ok { // un rango «@1..@2» o «@1..» (hasta la punta)
		a, b, _ := strings.Cut(spec, "..")
		from, _ = strconv.Atoi(strings.TrimPrefix(a, "@"))
		tx = j.tip()
		if b != "" {
			tx, _ = strconv.Atoi(strings.TrimPrefix(b, "@"))
		}
	}
	if tx < 1 || tx > j.tip() || from < 0 || from > j.tip() {
		return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
	}
	only, _ := args["path"].(string)
	files := []map[string]any{}
	for _, f := range edBetween(j.trees[from], j.trees[tx]) {
		if p, _ := f["path"].(string); only == "" || p == only || strings.HasPrefix(p, only+"/") {
			files = append(files, f)
		}
	}
	return map[string]any{"files": files, "stat_only": true}, nil
}

func (j *edToy) revertsSent() []map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.reverts
}

const revURL = "/equipo/jig/cambio/2/revertir"

// envioApagado es el primer botón de envío de un formulario en el que Intro no debe decidir nada.
const envioApagado = `<button type="submit" disabled hidden></button>`

func revForm(motive string) url.Values { return url.Values{"motivo": {motive}, "envio": {"k1"}} }

func TestRevertirDesdeLaWeb(t *testing.T) {
	e, toy := newEdEnv(t)

	// El botón está en los cambios con un anterior, no en @1.
	expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, revURL)
	if w := e.get(t, "/equipo/jig/cambio/1"); strings.Contains(w.Body.String(), "/revertir") {
		t.Error("@1 no se revierte: no debe tener botón")
	}
	expect(t, e.get(t, "/equipo/jig/cambio/1/revertir"), 422, "es el primer cambio")

	// La página enseña qué se deshace y no escribe nada.
	expect(t, e.get(t, revURL), 200, "Revertir @2", "A llama a x", "a.go", "vuelve a como estaba", "-func B() {}", `name="motivo"`)
	// Intro en el motivo no revierte: el primer botón de envío del formulario va apagado.
	expect(t, e.get(t, revURL), 200, envioApagado)
	expect(t, e.postForm(t, revURL, revForm("")), 422, "Escribe por qué se revierte")
	if n := len(toy.revertsSent()); n != 0 {
		t.Fatalf("todavía no se debía pedir nada a jig: %d", n)
	}

	edRedirect(t, e.postForm(t, revURL, revForm("B sobraba")), "/equipo/jig/cambio/3")
	if got, _ := toy.file(3, "a.go"); got != edA1 {
		t.Errorf("a.go en @3: %q", got)
	}
	sent := toy.revertsSent()
	if len(sent) != 1 || sent[0]["motive"] != "B sobraba" || sent[0]["agent"] != "ana" || sent[0]["human"] != "ana" || num(sent[0]["tx"]) != 2 {
		t.Fatalf("revert mandado a jig: %v", sent)
	}

	// Ya deshecho: se dice y no hay formulario.
	w := e.get(t, revURL)
	expect(t, w, 200, "No hay nada que revertir")
	if strings.Contains(w.Body.String(), `name="motivo"`) {
		t.Error("sin nada que revertir no hay formulario")
	}
	expect(t, e.postForm(t, revURL, revForm("otra vez")), http.StatusConflict, "No hay nada que revertir")
}

func TestRevertirQueChoca(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("eva", "cambia a otra vez", "a.go", "package a\n\nfunc C() {}\n", false)

	expect(t, e.get(t, revURL), 200, "Choca con cambios posteriores", "Archivos que chocan", "a.go", "/equipo/jig/cambio/3/revertir", "Revertir antes @3")
	expect(t, e.postForm(t, revURL, revForm("fuera")), http.StatusConflict, "Choca con cambios posteriores")
	edNoCambio(t, toy, 3)
}

func TestRevertirRetenidoSinPermisoYJigViejo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.retener()
	expect(t, e.postForm(t, revURL, revForm("fuera")), 200, "La reversión espera una aprobación", "A1")
	edNoCambio(t, toy, 2)

	toy.mu.Lock()
	toy.hold, toy.noRevert = false, true
	toy.mu.Unlock()
	expect(t, e.get(t, revURL), 409, "jigd es demasiado viejo")

	// Sin sesión no se ve la página ni se puede pedir: lo privado no existe y en lo público la página manda a entrar.
	toy.mu.Lock()
	toy.noRevert = false
	toy.mu.Unlock()
	before := len(toy.revertsSent())
	anon := &env{srv: e.srv, h: e.h, service: e.service, q: e.q, pl: e.pl}
	if w := anon.get(t, revURL); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión en lo privado, GET: %d", w.Code)
	}
	if w := anon.postForm(t, revURL, revForm("fuera")); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión en lo privado, POST: %d", w.Code)
	}
	e.sql(t, "UPDATE projects SET visibility = 'public' WHERE slug = 'jig'")
	if w := anon.get(t, revURL); w.Code != http.StatusSeeOther {
		t.Errorf("sin sesión, GET: %d", w.Code)
	}
	if w := anon.postForm(t, revURL, revForm("fuera")); w.Code == http.StatusOK {
		t.Errorf("sin sesión, POST: %d", w.Code)
	}
	if w := anon.get(t, "/equipo/jig/cambio/2"); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/revertir") {
		t.Errorf("sin sesión se ve el cambio público y no hay botón: %d", w.Code)
	}
	edNoCambio(t, toy, 2)
	if n := len(toy.revertsSent()); n != before {
		t.Errorf("sin sesión llegó algo a jig: %d", n-before)
	}
}

// Revertir lo que añadió muchos archivos: la página dice cuáles se borran y, confirmada así, entra aunque jig lo frene.
func TestRevertirBorradoMasivo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.mu.Lock()
	next := edClone(toy.trees[toy.tip()])
	next["datos/a.csv"], next["datos/b.csv"], next["datos/c.csv"] = "1\n", "2\n", "3\n"
	n := toy.push("eva", "sube los datos", next)
	toy.brake = 1
	toy.mu.Unlock()
	page := "/equipo/jig/cambio/" + strconv.Itoa(n) + "/revertir"

	expect(t, e.get(t, page), 200, "Archivos que se borran", "Confirmar borra 3 archivos", "datos/a.csv", "datos/c.csv", `name="borrado"`)
	expect(t, e.get(t, "/equipo/jig/revertir-varios?cambios=%40"+strconv.Itoa(n)), 200, "Confirmar borra 3 archivos", `name="borrado"`)
	// Un envío que no vio la lista no salta el freno de jig.
	expect(t, e.postForm(t, page, revForm("sobran")), http.StatusConflict, "borra muchos archivos")
	if sent := toy.revertsSent(); len(sent) != 0 {
		t.Fatalf("sin confirmar no entra nada: %v", sent)
	}
	form := revForm("sobran")
	form.Set("borrado", "si")
	edRedirect(t, e.postForm(t, page, form), "/equipo/jig/cambio/"+strconv.Itoa(n+1))
	if sent := toy.revertsSent(); len(sent) != 1 || sent[0]["allow_mass_delete"] != true {
		t.Fatalf("lo mandado a jig: %v", sent)
	}
	if _, has := toy.file(n+1, "datos/a.csv"); has {
		t.Error("datos/a.csv debía borrarse")
	}
}
