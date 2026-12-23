package web

import "testing"

// Las páginas que recorren todos los proyectos de una organización pasan por el freno de lo caro.
func TestFrenoDePaginasDeOrganizacion(t *testing.T) {
	for _, page := range []string{"GET /orgs/{org}/dependencias", "GET /orgs/{org}/dependencias/uso", "GET /orgs/{org}/seguridad-de-proyectos"} {
		if !codePages[page] {
			t.Errorf("%s no tiene freno", page)
		}
	}
}
