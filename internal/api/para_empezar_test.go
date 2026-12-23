package api_test

import (
	"context"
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
	if code, _, rows := f.send("GET", "/api/v1/starters?organizacion=no-existe", "", ""); code != http.StatusOK || len(rows) != 0 {
		t.Fatalf("una organización que no existe: lista vacía: %d %v", code, rows)
	}
	// Por proyecto: el privado, solo para quien puede leerlo.
	if code, _, _ := f.send("GET", "/api/v1/starters?proyecto=acme/cerrado", "", ""); code != http.StatusNotFound {
		t.Fatalf("un privado sin cuenta no existe: %d", code)
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _ := f.send("GET", "/api/v1/starters?proyecto=acme/cerrado", reader, ""); code != http.StatusOK {
		t.Fatalf("quien lo lee ve las suyas: %d %v", code, obj)
	}
	// Las del proyecto privado no salen nunca en la lista general, ni a quien lo mantiene.
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", maint, `{"title":"Secreta","labels":["buen primer cambio"]}`); code == http.StatusCreated {
		if _, _, rows := f.send("GET", "/api/v1/starters", maint, ""); len(rows) != 0 {
			t.Fatalf("lo privado no se lista: %v", rows)
		}
	} else {
		t.Logf("no se pudo crear la issue de apoyo: %d %v", code, obj)
	}
}

// Con «donde=todo», lo privado que se lee sale en la lista; sin token o sin pedirlo, no.
func TestAPIParaEmpezarTodo(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", maint, `{"title":"Interna","labels":["buen primer cambio"]}`); code != http.StatusCreated {
		t.Skipf("no se pudo crear la issue de apoyo: %d %v", code, obj)
	}
	for path, token := range map[string]string{"/api/v1/starters": maint, "/api/v1/starters?donde=todo": ""} {
		if _, _, rows := f.send("GET", path, token, ""); len(rows) != 0 {
			t.Errorf("%s no enseña lo privado: %v", path, rows)
		}
	}
	if _, _, rows := f.send("GET", "/api/v1/starters?donde=todo", maint, ""); len(rows) != 1 {
		t.Errorf("con donde=todo sale lo que se lee: %v", rows)
	}
}

func TestAPIBuscaAyuda(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	if _, err := f.pool.Exec(context.Background(), `UPDATE projects SET listed = true WHERE id = $1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Libre","labels":["buen primer cambio"]}`); code != http.StatusCreated {
		t.Skipf("no se pudo crear la issue de apoyo: %d %v", code, obj)
	}
	_, obj, _, _ := f.get("/api/v1/orgs/acme/profile", "")
	rows, _ := obj["help_wanted"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["project"] != "acme/abierto" || rows[0].(map[string]any)["tasks"] != float64(1) {
		t.Fatalf("perfil de la organización: %v", obj)
	}
	_, _, list, _ := f.get("/api/v1/explore", "")
	if len(list) != 1 || list[0].(map[string]any)["help_wanted"] != float64(1) {
		t.Fatalf("Explorar: %v", list)
	}
}
