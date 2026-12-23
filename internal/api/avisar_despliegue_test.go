package api_test

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/deployments"
)

// deploy/avisar-despliegue.sh contra la API de verdad: la subida se para cuando tiene que pararse, con código distinto de 0.
func TestAvisarDespliegueParaLaSubida(t *testing.T) {
	for _, bin := range []string{"bash", "curl"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip("sin " + bin)
		}
	}
	f := setup(t)
	svc := f.withDeployments(t)
	ctx := context.Background()
	f.seedTrunk(t, f.pub, 5)
	carla := f.person(t, "carla", "maintainer")
	f.projectRole(t, f.pub, f.ana, "maintainer")
	f.projectRole(t, f.pub, carla, "maintainer")
	for _, in := range []deployments.EnvironmentInput{{Name: "pruebas", Position: 1}, {Name: "produccion", Position: 2, NeedsApproval: true, URL: "https://app.example.com"}} {
		if _, _, err := svc.SaveEnvironment(ctx, f.pub, whoOf(f.ana), in); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v1/projects/acme/abierto"
	url := f.servidor(t) + base
	dep := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectDeploy)
	rd := f.token(t, f.ana, f.ana, authz.ProjectRead)

	// sube dice si la subida llegó a hacerse.
	sube := func(url, token, env string, tx int) (bool, string) {
		t.Helper()
		cmd := exec.Command("bash", "-c", `set -euo pipefail; . ../../deploy/avisar-despliegue.sh; despliegue_empieza "$1"; echo SUBIDA; despliegue_termina 0`, "bash", strconv.Itoa(tx))
		cmd.Env = append(os.Environ(), "JIGHUB_DEPLOY_URL="+url, "JIGHUB_DEPLOY_TOKEN="+token, "JIGHUB_DEPLOY_ENV="+env)
		raw, err := cmd.CombinedOutput()
		out := string(raw)
		if token != "" && strings.Contains(out, token) {
			t.Fatal("el token salió en pantalla")
		}
		if (err == nil) != strings.Contains(out, "SUBIDA") {
			t.Fatalf("el código de salida no detiene la subida: %v %s", err, out)
		}
		return err == nil, out
	}
	count := func(env string) int {
		t.Helper()
		code, obj, _ := f.send("GET", base+"/deployments?environment="+env, rd, "")
		if code != 200 {
			t.Fatalf("historial: %d %v", code, obj)
		}
		return len(obj["data"].([]any))
	}

	if ok, out := sube("", "", "produccion", 3); !ok {
		t.Fatalf("sin configurar no hace nada: %s", out)
	}
	if ok, out := sube(url, "", "produccion", 3); ok || !strings.Contains(out, "JIGHUB_DEPLOY_TOKEN") {
		t.Fatalf("a medias: %s", out)
	}
	if ok, out := sube(url, dep, "pruebas", 2); !ok || count("pruebas") != 1 {
		t.Fatalf("sin protección: %s", out)
	}
	if ok, out := sube(url, rd, "pruebas", 3); ok || !strings.Contains(out, "negó") {
		t.Fatalf("un token sin project.deploy: %s", out)
	}
	if ok, out := sube(url, dep, "otro", 3); ok {
		t.Fatalf("un entorno que no está: %s", out)
	}
	// Pendiente de visto bueno: se para, y repetir no apunta otro pedido.
	for range 2 {
		if ok, out := sube(url, dep, "produccion", 3); ok || !strings.Contains(out, "visto bueno") {
			t.Fatalf("sin visto bueno: %s", out)
		}
	}
	if n := count("produccion"); n != 1 {
		t.Fatalf("pedidos: %d", n)
	}
	envs, err := svc.Environments(ctx, f.pub)
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := svc.History(ctx, f.pub, &envs[1].ID, nil, 1)
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if _, err := svc.Decide(ctx, f.pub, whoOf(carla), list[0].ID, true, "", 0); err != nil {
		t.Fatal(err)
	}
	if ok, out := sube(url, dep, "produccion", 3); !ok || count("produccion") != 1 {
		t.Fatalf("con el visto bueno: %s", out)
	}
	// Sin respuesta no se sabe si está protegido: se trata como protegido.
	if ok, out := sube("http://127.0.0.1:1"+base, dep, "pruebas", 4); ok || !strings.Contains(out, "no contesta") {
		t.Fatalf("jighub caído: %s", out)
	}
}
