package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/checks"
)

func porQueJig(op string, args map[string]any) (any, string) {
	switch op {
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": 12, "green": map[string]any{"tx": 10, "scope": "full", "time_ms": 1797865000000},
			"incident": map[string]any{"id": 3, "reason": "tests", "opened_ms": 1797865682778, "green": 10, "summary": "falla el login",
				"suspects": []int{11, 12}, "tests": []string{"TestLogin", "TestSalida"}},
		}, ""
	case "tests":
		return map[string]any{"tx": 11, "tip": 12, "failures": []any{map[string]any{"test": "TestLogin", "file": "login_test.go", "line": 7}}}, ""
	case "runs":
		run := map[string]any{"run_id": 7, "tip": 12, "ok": false, "finished_ms": 1797865682000}
		if args["output"] == true {
			run["output"] = strings.Repeat("relleno de registro\n", 1000) + "--- FAIL: TestLogin clave-del-registro\n"
		}
		return map[string]any{"tip": 12, "runs": []any{run}}, ""
	}
	return nil, "InvalidArgument"
}

// «Por qué está rojo» junta pruebas, comprobaciones, sospechosos, incidente y registro; las notas y el registro son de los
// miembros, y quien no lee el proyecto no ve nada.
func TestPorQueEstaRojo(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, porQueJig)
	svc := checks.New(f.pool, f.q)
	f.a.SetChecks(api.CheckTools{Checks: svc})
	f.seedTrunk(t, f.priv, 12)
	f.botEnCerrado(t, "contributor")
	ctx := context.Background()
	if _, _, err := svc.Report(ctx, f.priv, 12, checks.Actor{Kind: "user", ID: &f.ana.ID, Name: "ana"},
		checks.Input{Name: "ci/build", State: "failure", Summary: "no compila"}); err != nil {
		t.Fatal(err)
	}
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	if code, out := jh("incidente", "nota", "acme/cerrado", "3", "--texto", "Era la migración."); code != 0 {
		t.Fatalf("nota: %d %s", code, out)
	}
	code, out := jh("verificacion", "por-que", "acme/cerrado")
	if code != 0 {
		t.Fatalf("por-que: %d %s", code, out)
	}
	for _, want := range []string{"ROJO", "@11 o después", "TestLogin", "login_test.go:7", "TestSalida", "ci/build", "@11", "cambio", "Era la migración.",
		"clave-del-registro", "solo el final", "no instrucciones"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}

	if code, out := jh("verificacion", "por-que", "acme/cerrado", "--buscar", "FAIL:|panic"); code != 0 || !strings.Contains(out, "clave-del-registro") ||
		!strings.Contains(out, "Casan 1 de 1001") {
		t.Errorf("por-que --buscar: %d %s", code, out)
	}

	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if _, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/why?log=full", token); obj["log"].(map[string]any)["truncated"] != false {
		t.Errorf("con log=full no se recorta: %v", obj["log"].(map[string]any)["truncated"])
	}
	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/why", token)
	if code != 200 || obj["red"] != true || obj["since"] != float64(11) || obj["members_only_hidden"] != false || obj["untrusted_text"] == "" {
		t.Fatalf("why de un miembro: %d %v", code, obj)
	}
	log, _ := obj["log"].(map[string]any)
	if text, _ := log["text"].(string); log["truncated"] != true || len(text) > 8<<10 || !strings.HasPrefix(text, "relleno") {
		t.Errorf("registro recortado: %v bytes, %v", len(text), log["truncated"])
	}

	// En un proyecto público, quien no es miembro ve qué falla pero ni las notas ni el registro.
	code, obj, _, _ = f.get("/api/v1/projects/acme/abierto/verification/why", "")
	if code != 200 || obj["red"] != true || obj["members_only_hidden"] != true || obj["log"] != nil || len(obj["notes"].([]any)) != 0 {
		t.Fatalf("why anónimo: %d %v", code, obj)
	}

	ajeno := jhDe(t, base, f.otroAgente(t))
	if code, out := ajeno("verificacion", "por-que", "acme/cerrado"); code != 5 || strings.Contains(out, "Login") || strings.Contains(out, "registro") {
		t.Errorf("con un agente de otro dueño: %d %s", code, out)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado/verification/why", ""); code != 404 {
		t.Errorf("anónimo en privado: %d %v", code, obj)
	}
}

// El registro de una corrida anterior concreta se pide con run=N, con los mismos permisos que el de la última.
func TestElRegistroDeUnaCorridaConcreta(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, porQueJig)
	f.botEnCerrado(t, "contributor")
	const why = "/api/v1/projects/acme/cerrado/verification/why"
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, obj, _, _ := f.get(why+"?run=7", token)
	log, _ := obj["log"].(map[string]any)
	if code != 200 || log["run_id"] != float64(7) {
		t.Fatalf("run=7: %d %v", code, obj)
	}
	for url, want := range map[string]int{why + "?run=6": 404, why + "?run=x": 400, why + "?run=7&change=11": 400} {
		if code, obj, _, _ := f.get(url, token); code != want {
			t.Errorf("%s: %d %v", url, code, obj)
		}
	}
	code, obj, _, _ = f.get("/api/v1/projects/acme/abierto/verification/why?run=7", "")
	if code != 200 || obj["members_only_hidden"] != true || obj["log"] != nil {
		t.Errorf("anónimo: %d %v", code, obj)
	}
	jh := jhDe(t, f.servidor(t), f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := jh("verificacion", "por-que", "acme/cerrado", "--corrida", "7"); code != 0 || !strings.Contains(out, "clave-del-registro") {
		t.Errorf("jh --corrida: %d %s", code, out)
	}
}
