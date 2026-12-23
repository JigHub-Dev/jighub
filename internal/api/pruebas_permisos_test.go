package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Todas las rutas de resultados de pruebas: sin token, nada; en un privado ajeno, como si no existiera; en un público, ni
// leer ni enviar con solo leer o siendo de fuera, aunque el token lo pida todo.
func TestPruebasRecibidasPermisosPorRuta(t *testing.T) {
	f := setup(t)
	f.withAnalysis(t, 0)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	// Beto no vale de «de fuera»: es de la organización y en el público contribuye.
	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, fuera, fuera, authz.ProjectRead, authz.ProjectLand, authz.ProjectChecks)
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, conv.New(f.pool, f.q), nil)})
	const pub, priv = "/api/v1/projects/acme/abierto", "/api/v1/projects/acme/cerrado"
	for _, x := range []struct{ method, path string }{
		{"POST", "/changes/1/analysis/junit"},
		{"POST", "/proposals/1/analysis/junit?version=1"},
		{"GET", "/changes/1/tests"},
		{"GET", "/proposals/1/tests"},
		{"GET", "/tests/flaky"},
		{"GET", "/tests/slow"},
	} {
		body := ""
		if x.method == "POST" {
			body = junitBad
		}
		for _, c := range []struct {
			who, path, token string
			want             int
		}{
			{"anónimo en público", pub, "", 401},
			{"anónimo en privado", priv, "", 401},
			{"de fuera en privado", priv, outsider, 404},
			{"de fuera en público", pub, outsider, 403},
			{"solo leer en público", pub, reader, 403},
			{"solo leer en privado", priv, reader, 403},
		} {
			if code, obj, _ := f.send(x.method, c.path+x.path, c.token, body); code != c.want {
				t.Errorf("%s %s, %s: %d, se esperaba %d %v", x.method, x.path, c.who, code, c.want, obj)
			}
		}
	}
}
