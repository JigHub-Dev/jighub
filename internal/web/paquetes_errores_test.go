package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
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

// Lo que se corta antes de atender contesta con la forma del registro y dice qué hacer.
func TestPaquetesDemasiadoGrande(t *testing.T) {
	e := newPkgEnv(t)
	for _, path := range []string{"/registry/npm/@equipo%2fdemo", "/registry/generic/equipo/demo/x/1/a.bin"} {
		r := httptest.NewRequest(http.MethodPut, "http://localhost:8080"+path, strings.NewReader("x"))
		r.Header.Set("Authorization", "Bearer "+e.publish)
		r.ContentLength = 1 << 40
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		expect(t, w, 413, `"code":"too_large"`, ".npmignore", "256 MiB")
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
