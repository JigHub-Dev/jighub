package web_test

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

// «Aplicar un parche» (internal/web/code_parche.go): primero la vista previa, después un solo cambio.

func parchePost(t *testing.T, e *subEnv, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	return e.send(t, "/equipo/jig/parche", b.Bytes(), w.FormDataContentType(), nil)
}

const parcheDeA = "--- a/a.go\n+++ b/a.go\n@@ -1,4 +1,4 @@\n package a\n \n func A() { x() }\n-func B() {}\n+func C() {}\n"

func TestParcheSeEnsenaAntesDeEntrar(t *testing.T) {
	e := newSubEnv(t)
	expect(t, e.get(t, "/equipo/jig/parche"), 200, "Aplicar un parche", `name="parche"`, `name="archivo"`)

	expect(t, parchePost(t, e, map[string]string{"accion": "ver", "parche": parcheDeA}), 200, "Todavía no se escribió nada", "func C() {}", `name="parche64"`, `value="aplicar"`)
	if e.toy.lands() != 0 {
		t.Fatal("la vista previa no escribe")
	}

	w := parchePost(t, e, map[string]string{"accion": "aplicar", "parche64": base64.StdEncoding.EncodeToString([]byte(parcheDeA)), "base": "2", "motivo": "cambia B por C"})
	if w.Code != http.StatusSeeOther || e.toy.lands() != 1 {
		t.Fatalf("aplicar: %d %d %.400s", w.Code, e.toy.lands(), body(w))
	}
	if got, _ := e.toy.file(3, "a.go"); got != "package a\n\nfunc A() { x() }\nfunc C() {}\n" {
		t.Errorf("a.go: %q", got)
	}
}

func TestParcheQueNoEncajaNoEscribe(t *testing.T) {
	e := newSubEnv(t)
	malo := "--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-esto no está\n+otra\n"
	expect(t, parchePost(t, e, map[string]string{"accion": "ver", "parche": malo}), 422, `name="parche"`)
	fuera := "--- /dev/null\n+++ b/../fuera.txt\n@@ -0,0 +1 @@\n+x\n"
	expect(t, parchePost(t, e, map[string]string{"accion": "ver", "parche": fuera}), 422, `name="parche"`)
	if e.toy.lands() != 0 {
		t.Fatalf("lands: %d", e.toy.lands())
	}
}
