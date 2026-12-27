package web_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
)

const pypiSimple = "/registry/pypi/equipo/simple/"

// pypiUpload es la subida de twine y de `uv publish`; extra pisa campos.
func (e pkgEnv) pypiUpload(t *testing.T, org, token, version, filename, content string, extra map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	sum := sha256.Sum256([]byte(content))
	fields := map[string]string{":action": "file_upload", "protocol_version": "1", "name": "Demo", "version": version,
		"requires_python": ">=3.9", "sha256_digest": hex.EncodeToString(sum[:])}
	for k, v := range extra {
		fields[k] = v
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile("content", filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(content))
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/registry/pypi/"+org+"/", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		r.SetBasicAuth("__token__", token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// Cada archivo llega de uno en uno a la misma versión y ninguno se cambia, tampoco escribiendo el número o el nombre de otra
// forma, ni después de retirarlo.
func TestPaquetesPyPINoSeSobrescribe(t *testing.T) {
	e := newPkgEnv(t)
	up := func(version, file, content string, extra map[string]string) *httptest.ResponseRecorder {
		return e.pypiUpload(t, "equipo", e.publish, version, file, content, extra)
	}
	const wheel, sdist = "demo-1.0.0-py3-none-any.whl", "demo-1.0.0.tar.gz"
	expect(t, e.pypiUpload(t, "equipo", e.read, "1.0.0", wheel, "rueda", nil), 404)
	expect(t, up("1.0.0", wheel, "rueda", map[string]string{"sha256_digest": strings.Repeat("0", 64)}), 422, "suma")
	expect(t, up("1.0.0", wheel, "rueda", map[string]string{"blake2_256_digest": strings.Repeat("0", 64)}), 422, "suma")
	expect(t, up("1.0.0", "otro-1.0.0-py3-none-any.whl", "rueda", nil), 422)
	expect(t, up("1.0.0", "demo-2.0-py3-none-any.whl", "rueda", nil), 422)
	expect(t, up("1.0.0", wheel, "rueda", nil), 200)
	expect(t, up("1.0.0", sdist, "fuente", nil), 200)
	for _, other := range [][2]string{{"1.0.0", wheel}, {"1.0.0", sdist}, {"1.0.0", "Demo-1.0.0-py3-none-any.whl"},
		{"1.0", "demo-1.0-py3-none-any.whl"}, {"1.0.0.0", "demo-1.0.0.0.tar.gz"}} {
		expect(t, up(other[0], other[1], "cambiada", nil), 409)
	}

	expect(t, e.do(t, http.MethodGet, pypiSimple+"demo/", e.read, nil), 200, `href="../../files/demo/`+wheel+"#sha256=", sdist+"</a>", `data-requires-python="&gt;=3.9"`)
	if w := e.do(t, http.MethodGet, "/registry/pypi/equipo/files/demo/"+wheel, e.read, nil); w.Code != 200 || w.Body.String() != "rueda" {
		t.Fatalf("descarga: %d %q", w.Code, w.Body)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE package_versions SET trashed_at = now()`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(t, http.MethodGet, pypiSimple+"demo/", e.read, nil), 200, "data-yanked=")
	expect(t, up("1.0.0", "demo-1.0.0-py2-none-any.whl", "tarde", nil), 409)

	// Retirada por una persona: la página queda vacía (no 404, que mandaría a uv a otro índice) y el número, gastado.
	expect(t, e.do(t, http.MethodDelete, "/api/v1/projects/equipo/demo/packages/pypi/demo/versions/1.0.0", e.publish, nil), 204)
	if page := expect(t, e.do(t, http.MethodGet, pypiSimple+"demo/", e.read, nil), 200); strings.Contains(page, "<a ") {
		t.Fatalf("quedan archivos: %s", page)
	}
	expect(t, up("1.0.0", wheel, "otra", nil), 409)
	expect(t, up("1", "demo-1-py3-none-any.whl", "otra", nil), 409)
}

// Ataque: sin permiso, un paquete privado contesta en todas sus direcciones lo mismo que uno que no existe.
func TestPaquetesPyPIPrivadoNoSeDelata(t *testing.T) {
	e := newPkgEnv(t)
	expect(t, e.pypiUpload(t, "equipo", e.publish, "1.0.0", "demo-1.0.0.tar.gz", "secreto", nil), 200)
	stranger := e.mint("ajeno", authz.UserRead) // project.read ya daría package.read
	same := func(token, private, missing string) {
		t.Helper()
		a, b := e.do(t, http.MethodGet, private, token, nil), e.do(t, http.MethodGet, missing, token, nil)
		if a.Code != 404 || b.Code != 404 || a.Body.String() != b.Body.String() {
			t.Errorf("%s se distingue de %s: %d %s / %d %s", private, missing, a.Code, a.Body, b.Code, b.Body)
		}
	}
	for _, token := range []string{"", stranger} {
		same(token, pypiSimple+"demo/", pypiSimple+"nada/")
		same(token, "/registry/pypi/equipo/files/demo/demo-1.0.0.tar.gz", "/registry/pypi/equipo/files/nada/nada-1.0.0.tar.gz")
	}
	// La raíz: a quien no es de la organización, como si no existiera; el token ajeno es de una dueña y no ve el paquete.
	same("", pypiSimple, "/registry/pypi/ninguna/simple/")
	if page := e.do(t, http.MethodGet, pypiSimple, stranger, nil).Body.String(); strings.Contains(page, "demo") {
		t.Errorf("la raíz enseña un paquete que no puede leer: %s", page)
	}
	// Las redirecciones de forma salen igual haya o no paquete.
	for _, name := range []string{"demo", "nada"} {
		w := e.do(t, http.MethodGet, pypiSimple+name, "", nil)
		if w.Code != 301 || w.Header().Get("Location") != name+"/" {
			t.Errorf("%s: %d %q", name, w.Code, w.Header().Get("Location"))
		}
	}
	// Publicar sin poder: igual haya organización o no, y sin haber guardado nada.
	for _, token := range []string{"", stranger, e.read} {
		a := e.pypiUpload(t, "equipo", token, "2.0.0", "demo-2.0.0.tar.gz", "x", nil)
		b := e.pypiUpload(t, "ninguna", token, "2.0.0", "demo-2.0.0.tar.gz", "x", nil)
		if a.Code == 200 || a.Code != b.Code || strings.ReplaceAll(a.Body.String(), "equipo", "ninguna") != b.Body.String() {
			t.Errorf("publicar se distingue: %d %s / %d %s", a.Code, a.Body, b.Code, b.Body)
		}
	}
}
