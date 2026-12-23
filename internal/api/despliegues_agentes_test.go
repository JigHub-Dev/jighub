package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// Un agente apunta, mueve y pide la vuelta atrás con project.deploy, y queda en la auditoría; sin el permiso, sin pertenecer o
// siendo de otro dueño recibe un no, y el visto bueno sigue siendo de personas.
func TestDespliegueDeAgente(t *testing.T) {
	f := setup(t)
	svc := f.withDeployments(t)
	ctx := context.Background()
	f.seedTrunk(t, f.priv, 5)
	f.botEnCerrado(t, "contributor")
	for _, in := range []deployments.EnvironmentInput{{Name: "pruebas", Position: 1}, {Name: "produccion", Position: 2, PeopleOnly: true, Deployers: []string{"ana"}}} {
		if _, _, err := svc.SaveEnvironment(ctx, f.priv, whoOf(f.ana), in); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/projects/acme/cerrado"
	rollback := base + "/environments/pruebas/rollback"
	dep := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectDeploy)
	rd := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	otro := f.otroAgente(t)

	for _, tx := range []int{2, 4} {
		code, obj, _ := f.send("POST", base+"/deployments", dep, `{"environment":"pruebas","tx":`+strconv.Itoa(tx)+`}`)
		if code != 201 {
			t.Fatalf("apuntar @%d: %d %v", tx, code, obj)
		}
		if code, obj, _ := f.send("POST", base+"/deployments/"+obj["id"].(string)+"/status", dep, `{"state":"correcto"}`); code != 200 {
			t.Fatalf("correcto: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", rollback, rd, ""); code != 403 {
		t.Fatalf("sin project.deploy: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", rollback, otro, ""); code != 403 && code != 404 {
		t.Fatalf("agente de otro dueño: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/environments/produccion/rollback", dep, ""); code != 403 {
		t.Fatalf("entorno de personas elegidas: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", rollback, dep, "")
	// Volver atrás retira cambios: el agente lo pide, lo decide una persona y ve qué se retiraría.
	if code != 201 || obj["rollback"] != true || obj["tx"] != float64(2) || obj["agent"] != true || obj["state"] != "pedido" || obj["retires"] == nil {
		t.Fatalf("vuelta atrás: %d %v", code, obj)
	}
	vuelta := base + "/deployments/" + obj["id"].(string)
	if code, obj, _ := f.send("POST", vuelta+"/status", dep, `{"state":"en_curso"}`); code != 409 {
		t.Fatalf("empezó sin visto bueno: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", vuelta+"/approve", dep, `{"replaces":4}`); code != 403 {
		t.Fatalf("un agente aprobó: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE actor_id = $1 AND token_id IS NOT NULL AND action IN ('deploy.request', 'deploy.status')`, f.bot.ID).Scan(&n); err != nil || n != 5 {
		t.Fatalf("auditoría: %d %v", n, err)
	}

	servidor := f.servidor(t)
	jh := jhDe(t, servidor, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectDeploy, authz.UserRead))
	if code, out := jh("despliegues", "acme/cerrado"); code != 0 || !strings.Contains(out, "@4 en pruebas") {
		t.Fatalf("jh despliegues: %d %s", code, out)
	}
	ajeno := jhDe(t, servidor, otro)
	for _, args := range [][]string{{"entornos", "acme/cerrado"}, {"despliegues", "acme/cerrado"}, {"despliegue", "anotar", "acme/cerrado", "pruebas", "@3"}, {"entorno", "volver", "acme/cerrado", "pruebas"}} {
		if code, out := ajeno(args...); code == 0 || strings.Contains(out, "@4") {
			t.Errorf("%v con un agente de otro dueño: %d %s", args, code, out)
		}
	}
}
