package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Revertir varios cambios desde la web (internal/web/revertir_varios.go), contra el jigd de juguete de code_edicion_test.go. El
// proyecto queda en @4: @2 y @4 tocan a.go; @3, README.md.

const variosURL = "/equipo/jig/revertir-varios"

func variosEnv(t *testing.T) (*env, *edToy) {
	t.Helper()
	e, toy := newEdEnv(t)
	toy.externo("eva", "retoca el README", "README.md", "# Hola\n\nOtro texto.\n", false)
	toy.externo("eva", "cambia a otra vez", "a.go", "package a\n\nfunc C() {}\n", false)
	return e, toy
}

func revertManyForm(changes, motive, seen string) url.Values {
	return url.Values{"cambios": {changes}, "motivo": {motive}, "envio": {"k1"}, "visto": {seen}}
}

func variosSeen(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`name="visto" value="([0-9a-f]+)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("la vista previa no trae el formulario de confirmar: %.600s", page)
	}
	return m[1]
}

func variosSent(toy *edToy) []int {
	var out []int
	for _, args := range toy.revertsSent() {
		out = append(out, int(num(args["tx"])))
	}
	return out
}

func TestRevertirVarios(t *testing.T) {
	e, toy := variosEnv(t)

	expect(t, e.get(t, "/equipo/jig/tronco"), http.StatusOK, variosURL, "Revertir varios")
	expect(t, e.get(t, variosURL), http.StatusOK, "Cambios recientes", `name="tx"`)

	// Solo @2: @4 tocó lo mismo y no está elegido, así que choca y no se puede confirmar.
	b := expect(t, e.get(t, variosURL+"?cambios=2"), http.StatusOK, "choca", "Añadir también @4")
	notContain(t, "con un choque seguro no hay formulario", b, `name="motivo"`)

	// Los dos: @4 entra limpio y con él @2. Nada se escribe al mirar.
	b = expect(t, e.get(t, variosURL+"?tx=2&tx=4"), http.StatusOK, "entra limpio", "Revertir 2 cambios")
	seen := variosSeen(t, b)
	if !strings.Contains(b, envioApagado) {
		t.Error("Intro en el motivo no debe revertir varios")
	}
	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @4", "", seen)), http.StatusUnprocessableEntity, "Escribe por qué se revierte")
	if n := len(toy.revertsSent()); n != 0 {
		t.Fatalf("todavía no se debía pedir nada a jig: %d", n)
	}

	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @4", "sobraban", seen)), http.StatusOK, "2 cambios revertidos")
	if got := variosSent(toy); !slices.Equal(got, []int{4, 2}) {
		t.Fatalf("se revierte del más nuevo al más viejo: %v", got)
	}
	if got, _ := toy.file(6, "a.go"); got != edA1 {
		t.Errorf("a.go en @6: %q", got)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'code.revert'`); n != 2 {
		t.Errorf("auditoría: %d", n)
	}

	// Repetir no revierte dos veces.
	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @4", "sobraban", "")), http.StatusConflict, "No queda nada que revertir")
	edNoCambio(t, toy, 6)
	if n := len(toy.revertsSent()); n != 2 {
		t.Errorf("la repetición llegó a jig: %d", n)
	}
}

func TestRevertirVariosAMitad(t *testing.T) {
	e, toy := variosEnv(t)
	toy.mu.Lock()
	toy.noEntra = 2
	toy.mu.Unlock()

	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @3", "fuera", "")), http.StatusConflict, "choca") // @4 toca a.go: nada se escribe
	edNoCambio(t, toy, 4)

	expect(t, e.postForm(t, variosURL, revertManyForm("@2..@4", "fuera", "")), http.StatusOK, "2 cambios revertidos", "1 sin revertir", "no entró", "Revisar lo que queda")
	edNoCambio(t, toy, 6)

	toy.mu.Lock()
	toy.noEntra = 0
	toy.mu.Unlock()
	expect(t, e.postForm(t, variosURL, revertManyForm("@2..@4", "fuera", "")), http.StatusOK, "1 cambio revertido", "ya estaba revertido")
	edNoCambio(t, toy, 7)
	if got := variosSent(toy); !slices.Equal(got, []int{4, 3, 2, 2}) {
		t.Errorf("lo mandado a jig: %v", got)
	}
}

func TestRevertirVariosVistaVieja(t *testing.T) {
	e, toy := variosEnv(t)
	seen := variosSeen(t, expect(t, e.get(t, variosURL+"?cambios=3"), http.StatusOK))
	toy.externo("eva", "otro README", "README.md", "# Hola\n\nTercero.\n", false)
	expect(t, e.postForm(t, variosURL, revertManyForm("@3", "fuera", seen)), http.StatusConflict, "El tronco cambió desde la vista previa")
	edNoCambio(t, toy, 5)
}

func TestRevertirVariosRetenidoYPermisos(t *testing.T) {
	e, toy := variosEnv(t)
	toy.retener()
	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @4", "fuera", "")), http.StatusOK, "1 esperando aprobación", "sin intentar")
	edNoCambio(t, toy, 4)

	// Con su reversión esperando no se pide otra, ni se toca lo que depende de ella.
	toy.mu.Lock()
	toy.hold = false
	toy.mu.Unlock()
	expect(t, e.postForm(t, variosURL, revertManyForm("@2 @4", "fuera", "")), http.StatusConflict, "hasta que se apruebe")
	if got := variosSent(toy); !slices.Equal(got, []int{4}) {
		t.Errorf("lo mandado a jig: %v", got)
	}

	anon := &env{srv: e.srv, h: e.h, service: e.service, q: e.q, pl: e.pl}
	if w := anon.get(t, variosURL); w.Code != http.StatusNotFound {
		t.Errorf("sin sesión en lo privado: %d", w.Code)
	}
}
