package api

import "testing"

// Las lecturas que recorren todos los proyectos de una organización pasan por el freno de lo caro.
func TestFrenoDeLecturasDeOrganizacion(t *testing.T) {
	for _, route := range []string{
		"GET /api/v1/orgs/{org}/dependency-alerts",
		"GET /api/v1/orgs/{org}/dependency-usage",
		"GET /api/v1/orgs/{org}/security-overview",
	} {
		if !codeRoutes[route] {
			t.Errorf("%s no tiene freno", route)
		}
	}
}
