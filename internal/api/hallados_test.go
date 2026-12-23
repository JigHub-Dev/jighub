package api_test

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// Un secreto pegado en un issue avisa a quien responde por él, que lo anula en un paso. Quien lo pegó, o cualquier otra cuenta,
// no lo ve en su lista ni puede anularlo desde ella.
func TestUnSecretoEscritoEnUnIssueSoloLoAnulaQuienResponde(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	secreto := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead)
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.AccountSessions)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment, authz.UserRead, authz.AccountSessions)

	nadie := "jh_pat_" + strings.Repeat("Z", 40)
	if code, obj, _ := f.send("POST", base+"/issues", beto, `{"title":"Mirad","body":"está en el registro: `+secreto+` y `+nadie+`"}`); code != http.StatusCreated {
		t.Fatalf("abrir el issue: %d %v", code, obj)
	}
	if n, err := tokens.SweepSightings(ctx, f.pool); err != nil || n != 1 {
		t.Fatalf("pasada: %d %v", n, err)
	}
	var filas int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM token_sightings`).Scan(&filas); err != nil || filas != 1 {
		t.Fatalf("lo que no es de ninguna credencial no se conserva: %d %v", filas, err)
	}
	var quien, detalle string
	if err := f.pool.QueryRow(ctx, `SELECT resource_id, detail::text FROM audit_events WHERE action = 'credential.found_exposed'`).Scan(&quien, &detalle); err != nil {
		t.Fatal(err)
	}
	if quien != "ana" || strings.Contains(detalle, secreto) || !strings.Contains(detalle, "acme/abierto") {
		t.Errorf("aviso para %q: %s", quien, detalle)
	}

	lista := func(token string) []any {
		code, obj, _ := f.send("GET", "/api/v1/user/leaked-tokens", token, "")
		if code != http.StatusOK {
			t.Fatalf("lista: %d %v", code, obj)
		}
		got, _ := obj["exposed"].([]any)
		return got
	}
	mias := lista(ana)
	if len(mias) != 1 {
		t.Fatalf("la de ana: %v", mias)
	}
	hallado := mias[0].(map[string]any)
	id, _ := hallado["id"].(string)
	// Un token sin project.read ve el hallazgo, pero no de qué proyecto es.
	if hallado["where"] != "un sitio que no puedes abrir" || hallado["account"] != "claude-ana" {
		t.Errorf("hallazgo sin project.read: %v", hallado)
	}
	lee := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions)
	if otra := lista(lee); len(otra) != 1 || !strings.Contains(fmt.Sprint(otra[0].(map[string]any)["where"]), "acme/abierto") {
		t.Errorf("hallazgo con project.read: %v", otra)
	}
	if otras := lista(beto); len(otras) != 0 {
		t.Errorf("beto ve credenciales ajenas: %v", otras)
	}
	anular := "/api/v1/user/leaked-tokens/" + id + "/revoke"
	if code, _, _ := f.send("POST", anular, beto, ""); code != http.StatusNotFound {
		t.Errorf("beto anula lo ajeno: %d", code)
	}
	if code, _, _ := f.send("POST", anular, "", ""); code != http.StatusUnauthorized {
		t.Errorf("anular sin entrar: %d", code)
	}
	if code, _, _ := f.send("GET", "/api/v1/user", secreto, ""); code != http.StatusOK {
		t.Fatalf("la credencial no debe anularse sola ni a manos de otro: %d", code)
	}
	if code, obj, _ := f.send("POST", anular, ana, ""); code != http.StatusNoContent {
		t.Fatalf("anular: %s %v", strconv.Itoa(code), obj)
	}
	if code, _, _ := f.send("GET", "/api/v1/user", secreto, ""); code != http.StatusUnauthorized {
		t.Errorf("sigue valiendo: %d", code)
	}
	if quedan := lista(ana); len(quedan) != 0 {
		t.Errorf("lo anulado sigue en la lista: %v", quedan)
	}
}
