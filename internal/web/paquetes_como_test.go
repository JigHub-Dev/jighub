package web_test

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Sin abrir la web: cómo publicar e instalar con la dirección de la instalación, y si el token puede publicar.
func TestPaquetesComoPublicarEInstalar(t *testing.T) {
	e := newPkgEnv(t)
	const setup = "/api/v1/projects/equipo/demo/packages/setup"
	expect(t, e.do(t, http.MethodGet, setup, "", nil), 404)
	expect(t, e.do(t, http.MethodGet, setup, e.read, nil), 200, `"can_publish":false`, "package.publish",
		"@equipo:registry=http://localhost:8080/registry/npm/", "audience=http://localhost:8080/registry", "jighub_project=demo")
	expect(t, e.do(t, http.MethodGet, setup, e.mint("publica y lee", authz.PackageRead, authz.PackagePublish), nil), 200, `"can_publish":true`)

	expect(t, e.do(t, http.MethodPut, npmDoc, e.publish, strings.NewReader(npmDocument(t, "1.0.0"))), 201)
	expect(t, e.do(t, http.MethodGet, "/api/v1/projects/equipo/demo/packages/npm/demo", e.read, nil), 200,
		`"command":"npm install @equipo/demo@1.0.0"`, "_authToken=${JIGHUB_TOKEN}")
	expect(t, e.do(t, http.MethodPut, "/registry/generic/equipo/demo/instalador/1.0/app.bin", e.publish, strings.NewReader("hola")), 201)
	expect(t, e.do(t, http.MethodGet, "/api/v1/projects/equipo/demo/packages/generic/instalador", e.read, nil), 200,
		"http://localhost:8080/registry/generic/equipo/demo/instalador/1.0/app.bin", "sha256sum -c")
}
