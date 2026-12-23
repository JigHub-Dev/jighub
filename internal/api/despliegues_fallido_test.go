package api_test

import (
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// Tras un despliegue fallido, el entorno dice cuál falló y a qué @N llevaría la vuelta atrás.
func TestElEntornoDiceElIntentoFallido(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	f.seedTrunk(t, f.pub, 5)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	if _, _, err := svc.SaveEnvironment(t.Context(), f.pub, whoOf(f.ana), deployments.EnvironmentInput{Name: "pruebas"}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectDeploy, authz.UserRead)
	base := "/api/v1/projects/acme/abierto"
	for _, step := range []struct {
		tx    int
		state string
	}{{2, "correcto"}, {4, "correcto"}, {5, "fallido"}} {
		code, obj, _ := f.send("POST", base+"/deployments", tok, `{"environment":"pruebas","tx":`+strconv.Itoa(step.tx)+`}`)
		if code != 201 {
			t.Fatalf("apuntar @%d: %d %v", step.tx, code, obj)
		}
		if code, obj, _ := f.send("POST", base+"/deployments/"+obj["id"].(string)+"/status", tok, `{"state":"`+step.state+`"}`); code != 200 {
			t.Fatalf("%s: %d %v", step.state, code, obj)
		}
	}
	code, obj, _ := f.send("GET", base+"/environments", tok, "")
	if code != 200 {
		t.Fatalf("entornos: %d %v", code, obj)
	}
	env := obj["data"].([]any)[0].(map[string]any)
	last, _ := env["last_failed"].(map[string]any)
	if last == nil || last["tx"] != float64(5) || env["rollback_tx"] != float64(2) {
		t.Fatalf("intento fallido y vuelta: %v", env)
	}
	jh := jhDe(t, f.servidor(t), tok)
	if code, out := jh("entornos", "acme/abierto"); code != 0 || !strings.Contains(out, "El último intento falló: @5") || !strings.Contains(out, "volver a @2") {
		t.Fatalf("jh entornos: %d %s", code, out)
	}
}
