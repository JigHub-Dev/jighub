package web_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// Con el buscador fallando, la página, la descarga y la búsqueda entre proyectos lo dicen con un 503, nunca «sin resultados».
func TestBuscadorCaidoNoEsSinResultados(t *testing.T) {
	repo := busqRepo(0)
	repo.Answer = func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		return nil, &jigd.Error{Code: "Internal", Message: "roto"}, op == "code_search"
	}
	e := newBusqEnv(t, repo)
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip) SELECT id, 2 FROM projects WHERE slug = 'jig'
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 2`)
	for _, url := range []string{B + "&q=aguja", B + "&q=aguja&formato=csv", "/buscar/codigo?q=aguja"} {
		b := expect(t, e.get(t, url), http.StatusServiceUnavailable)
		mustContain(t, url, b, "o se pudo buscar")
		notContain(t, url, b, "No hay coincidencias", "Sin coincidencias")
	}
}

// Por el socket, o con el jigd de jig, no hay `code_search`: la web, la API y «por hacer» dicen que la búsqueda no está
// disponible, y a quien no lee el proyecto le contestan como si no existiera.
func TestSinBuscadorSeDiceQueNoEstaDisponible(t *testing.T) {
	repo := busqRepo(0)
	repo.Answer = func(op string, _ map[string]any) (any, *jigd.Error, bool) {
		return nil, &jigd.Error{Code: jigd.CodeOutdated, Message: "no existe"}, op == "code_search"
	}
	e := newBusqEnv(t, repo)
	e.sql(t, `UPDATE projects SET visibility = 'private' WHERE slug = 'jig'`)
	e.sql(t, `INSERT INTO trunk_index_state (project_id, indexed_tip) SELECT id, 2 FROM projects WHERE slug = 'jig'
		ON CONFLICT (project_id) DO UPDATE SET indexed_tip = 2`)
	other, nadie := e.conRol(t, "nadie", "jig", "reader")
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, nadie.ID)
	other.sessionFor(t, nadie.ID)
	token := map[*env]string{e: e.newToken(t, "ana", "project.read"), other: other.newToken(t, "nadie", "project.read")}

	const falta = "úsqueda de código no está disponible"
	webs := []string{"/equipo/%s/buscar?modo=texto&q=aguja", "/equipo/%s/buscar?modo=texto&q=aguja&formato=csv", "/equipo/%s/por-hacer"}
	apis := []string{"/api/v1/projects/equipo/%s/todos", "/api/v1/search/code?q=aguja+proyecto:equipo/%s"}
	ask := func(who *env, format, project string) *httptest.ResponseRecorder {
		cred := ""
		if strings.HasPrefix(format, "/api/") {
			cred = token[who]
		}
		return who.trae(strings.Replace(format, "%s", project, 1), cred)
	}
	for _, format := range append(append([]string{"/buscar/codigo?q=aguja", "/api/v1/search/code?q=aguja"}, webs...), apis...) {
		b := expect(t, ask(e, format, "jig"), http.StatusServiceUnavailable)
		mustContain(t, format, b, falta)
		notContain(t, format, b, "No hay coincidencias", "Sin coincidencias", `"matches":0`)
	}
	for _, format := range append(slices.Clone(webs), apis...) {
		got, none := ask(other, format, "jig"), ask(other, format, "nada")
		same := got.Code == none.Code
		if strings.HasPrefix(format, "/api/") {
			same = same && sinPeticion(got) == strings.ReplaceAll(sinPeticion(none), "nada", "jig")
		}
		if !same || got.Code == http.StatusServiceUnavailable || strings.Contains(body(got), falta) {
			t.Errorf("%s: a quien no lo lee %d, y uno que no existe %d: %.300s", format, got.Code, none.Code, body(got))
		}
	}
}
