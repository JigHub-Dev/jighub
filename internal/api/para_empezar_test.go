package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPIParaEmpezar(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	if code, obj, _ := f.send("GET", "/api/v1/starters", "", ""); code != http.StatusOK {
		t.Fatalf("es un directorio público: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", "/api/v1/starters?para=nadie", "", ""); code != http.StatusBadRequest {
		t.Fatalf("para que no existe: %d %v", code, obj)
	}
	// Las del proyecto privado no salen nunca, ni a quien lo mantiene.
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", maint, `{"title":"Secreta","labels":["buen primer cambio"]}`); code == http.StatusCreated {
		if _, _, rows := f.send("GET", "/api/v1/starters", maint, ""); len(rows) != 0 {
			t.Fatalf("lo privado no se lista: %v", rows)
		}
	} else {
		t.Logf("no se pudo crear la issue de apoyo: %d %v", code, obj)
	}
}
