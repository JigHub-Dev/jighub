package deployments_test

import (
	"testing"

	"jighub/internal/deployments"
)

func TestVariablesEInsigniaDeUnEntorno(t *testing.T) {
	e := setup(t)
	vars, err := deployments.ParseVariables("REGION=us-east-1\r\n\r\nGRUPO = web=1\n")
	if err != nil || vars["REGION"] != "us-east-1" || vars["GRUPO"] != " web=1" {
		t.Fatalf("leer: %v %v", err, vars)
	}
	if got := deployments.FormatVariables(vars); got != "GRUPO= web=1\nREGION=us-east-1\n" {
		t.Errorf("escribir: %q", got)
	}
	_, err = deployments.ParseVariables("suelta")
	wantKind(t, "sin igual", err, deployments.KindInvalid, "invalid")

	_, _, err = e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo", Variables: map[string]string{"1X": "a"}})
	wantKind(t, "nombre", err, deployments.KindInvalid, "invalid")
	_, _, err = e.svc.SaveEnvironment(e.ctx, e.p, who(e.owner), deployments.EnvironmentInput{Name: "malo",
		Variables: map[string]string{"AWS_ACCESS_KEY_ID": "AKIA" + "Q3EGRIUMPLN7RBXZ"}})
	wantKind(t, "una clave no se guarda", err, deployments.KindInvalid, "invalid")

	e.environment(t, deployments.EnvironmentInput{Name: "produccion", Variables: vars, PublicBadge: true})
	e.environment(t, deployments.EnvironmentInput{Name: "pruebas"})
	env, err := e.svc.Environment(e.ctx, e.p, "produccion")
	if err != nil || env.Variables["REGION"] != "us-east-1" || !env.PublicBadge {
		t.Fatalf("guardado: %v %+v", err, env)
	}
	d := e.request(t, who(e.owner), "produccion", 3)
	if _, err := e.svc.SetState(e.ctx, e.p, who(e.owner), d.ID, deployments.StateOK, "", ""); err != nil {
		t.Fatal(err)
	}
	if tx, ok, err := e.svc.Badge(e.ctx, e.p, "produccion"); err != nil || !ok || tx != 3 {
		t.Errorf("insignia: %d %v %v", tx, ok, err)
	}
	if _, ok, err := e.svc.Badge(e.ctx, e.p, "pruebas"); err != nil || ok {
		t.Errorf("sin publicar no hay insignia: %v %v", ok, err)
	}
}
