package web_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/packages"
)

// Un «no» al publicar dice qué pasa y qué hacer, sin distinguir lo privado de lo que no existe.
func TestPaquetesPublicarMalDiceQueHacer(t *testing.T) {
	e := newPkgEnv(t)
	// Un token que no ve paquetes: no distingue el proyecto que hay del que no.
	blind := e.mint("solo comentar", authz.ProjectComment)
	for _, project := range []string{"demo", "no-existe"} {
		path := "/registry/generic/equipo/" + project + "/x/1/a.bin"
		expect(t, e.do(t, http.MethodPut, path, blind, strings.NewReader("x")), 404, "No puedes publicar en «equipo/"+project+"»", "package.publish")
	}
	expect(t, e.do(t, http.MethodPut, "/registry/npm/@equipo%2fdemo", blind, strings.NewReader(npmDocument(t, "1.0.0"))), 404, "No puedes publicar en «@equipo»")
	for _, path := range []string{"/registry/npm/demo", "/registry/npm/@equipo%2fDemo"} {
		expect(t, e.do(t, http.MethodPut, path, e.publish, strings.NewReader("{}")), 422, "invalid_name", "@organización/nombre")
	}
	expect(t, e.do(t, http.MethodPut, "/registry/npm/-/user/org.couchdb.user:ana", "", strings.NewReader("{}")), 404, "_authToken")
	expect(t, e.do(t, http.MethodPut, "/registry/generic/equipo/demo/x/1", e.publish, strings.NewReader("x")), 422, "nombre/versión/archivo")
	expect(t, e.do(t, http.MethodPost, "/registry/generic/equipo/demo/x/1/a.bin", e.publish, strings.NewReader("x")), 405, "PUT")
	expect(t, e.do(t, http.MethodPut, "/registry/npm/@equipo%2fdemo", e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	expect(t, e.do(t, http.MethodPut, "/registry/npm/@equipo%2fdemo", e.publish,
		strings.NewReader(npmDocumentWith(t, "1.1.0", "latest", `,"jighub":{"project":"otro"}`))), 409, "equipo/demo", "jighub.project")
}

// Lo que se corta antes de atender contesta con la forma del registro, con el tope de su formato y sin los de otros. El tope
// se aplica, no solo se dice: tampoco entra lo que no declara cuánto ocupa.
func TestPaquetesDemasiadoGrande(t *testing.T) {
	e := newPkgEnv(t)
	says := []string{"npm: .tgz de hasta 100 MiB", "Archivos sueltos: 256 MiB", "Cargo: .crate de hasta 50 MiB", "PyPI: cada rueda o sdist, hasta 100 MiB", "capas de hasta 2 GiB y manifiestos de 4 MiB"}
	for _, c := range []struct {
		method, path string
		declared     int64 // justo lo que ya no cabe en esa dirección, o más
		format       int
	}{
		{http.MethodPut, "/registry/npm/@equipo%2fdemo", packages.MaxNPMFile * 2, 0},
		{http.MethodPut, "/registry/generic/equipo/demo/x/1/a.bin", packages.MaxGenericFile + 1<<10 + 1, 1},
		{http.MethodPut, "/registry/cargo/equipo/api/v1/crates/new", packages.MaxCargoUpload + 1, 2},
		{http.MethodPost, "/registry/pypi/equipo/", packages.MaxPyPIFile * 2, 3},
		{http.MethodPatch, "/v2/equipo/demo/blobs/uploads/x", packages.MaxOCIBlob + 2, 4},
		{http.MethodPut, "/v2/equipo/demo/manifests/1", packages.MaxOCIManifest + 2, 4},
	} {
		r := httptest.NewRequest(c.method, "http://localhost:8080"+c.path, strings.NewReader("x"))
		r.Header.Set("Authorization", "Bearer "+e.publish)
		r.ContentLength = c.declared
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		body := expect(t, w, 413, `"code":"too_large"`, says[c.format])
		for i, other := range says {
			if i != c.format && strings.Contains(body, other) {
				t.Errorf("%s dice el tope de otro formato: %s", c.path, body)
			}
		}
		if strings.Contains(body, ".npmignore") != (c.format == 0) {
			t.Errorf("%s: %s", c.path, body)
		}
	}
	const url = "/registry/generic/equipo/demo/x/2/a.bin"
	expect(t, e.do(t, http.MethodPut, url, e.publish, io.LimitReader(ceros{}, packages.MaxGenericFile+1)), 413, "256 MiB")
	expect(t, e.do(t, http.MethodGet, url, e.read, nil), 404)
	manifest := io.LimitReader(ceros{}, packages.MaxOCIManifest+2)
	expect(t, e.do(t, http.MethodPut, "/v2/equipo/demo/manifests/1", e.publish, manifest), 413, "4 MiB")
}

type ceros struct{}

func (ceros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// Una versión o un archivo que faltan en un paquete que se ve no dicen que el paquete no existe.
func TestPaquetesFaltaLaVersion(t *testing.T) {
	e := newPkgEnv(t)
	const base = "/registry/generic/equipo/demo/x/"
	expect(t, e.do(t, http.MethodPut, base+"1/a.bin", e.publish, strings.NewReader("x")), 201)
	expect(t, e.do(t, http.MethodGet, base+"9/a.bin", e.read, nil), 404, "no tiene la versión 9")
	expect(t, e.do(t, http.MethodGet, base+"1/b.bin", e.read, nil), 404, "el suyo es «a.bin»")
	// Quien no ve el paquete sigue sin distinguirlo de uno que no existe.
	if body := e.do(t, http.MethodGet, base+"9/a.bin", "", nil).Body.String(); strings.Contains(body, "versión 9") {
		t.Fatal(body)
	}
}

// uv al subir solo enseña el texto del rechazo si no es JSON.
func TestPaquetesPyPITokenMaloEnTexto(t *testing.T) {
	e := newPkgEnv(t)
	body := expect(t, e.pypiUpload(t, "equipo", "roto", "1.0.0", "demo-1.0.0.tar.gz", "x", nil), 401, "El token no es válido")
	if strings.HasPrefix(body, "{") {
		t.Fatal(body)
	}
}

// Lo que va en un archivo y las órdenes van en bloques aparte, para que copiar uno funcione.
func TestPaquetesComoPublicarSeCopia(t *testing.T) {
	e := newPkgEnv(t)
	if _, err := e.pool.Exec(t.Context(), `UPDATE projects SET visibility = $1`, authz.VisPublic); err != nil {
		t.Fatal(err)
	}
	body := expect(t, e.do(t, http.MethodGet, "/equipo/demo/paquetes", "", nil), 200,
		`id="publicar-npm"`, `id="publicar-npm-config"`, `id="publicar-generic"`, `id="publicar-oci"`)
	if strings.Contains(body, `id="publicar-pypi-config"`) || strings.Contains(body, "--extra-index-url") {
		t.Fatal("al publicar en PyPI no va la configuración de instalar")
	}
}

// Sin token, con el esquema equivocado, con uno roto o sin permiso: cada uno dice qué hacer.
func TestPaquetesTokenDiceQueHacer(t *testing.T) {
	e := newPkgEnv(t)
	const url = "/registry/generic/equipo/demo/x/1/a.bin"
	expect(t, e.do(t, http.MethodPut, url, "", strings.NewReader("x")), 401, "package.publish", "_authToken")
	expect(t, e.do(t, http.MethodPut, url, "roto", strings.NewReader("x")), 401, "de CI dura minutos")
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/registry/npm/@equipo%2fdemo", nil)
	r.SetBasicAuth("ana", "x")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	expect(t, w, 401, "no _auth")
	expect(t, e.do(t, http.MethodPut, url, e.read, strings.NewReader("x")), 403, "quien mantiene")
	expect(t, e.do(t, http.MethodGet, "/registry/npm/@equipo%2fnada", "", nil), 404, "falta el token")
}
