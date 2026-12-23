package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/presupuesto"
	"jighub/internal/store"
)

// Los totales por periodo y por @N, con quién los envió; de un proyecto privado, solo quien lo ve.
func TestGastoDeTokensVer(t *testing.T) {
	f := setup(t)
	f.botEnCerrado(t, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	lector := f.token(t, f.bot, f.ana, authz.ProjectRead)
	ajeno := f.otroAgente(t)
	const url = "/api/v1/projects/acme/cerrado/token-usage"
	day := time.Now().UTC().Format(time.DateOnly)
	body := `{"entries":[{"key":"a","day":"` + day + `","model":"m","input_tokens":1,"output_tokens":2,"cache_read_tokens":3,"cache_write_tokens":4,"change":7},` +
		`{"key":"b","day":"` + day + `","model":"m","input_tokens":10}]}`
	if code, obj, _ := f.send("POST", url, bot, body); code != 200 {
		t.Fatalf("anotar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", url+"?days=7", lector, "")
	if code != 200 || obj["total"].(map[string]any)["total_tokens"] != float64(20) || len(obj["data"].([]any)) != 1 {
		t.Fatalf("periodo: %d %v", code, obj)
	}
	if line := obj["data"].([]any)[0].(map[string]any); line["account"] != f.bot.Handle || line["kind"] != "agent" {
		t.Fatalf("quién lo envió: %v", line)
	}
	code, obj, _ = f.send("GET", url+"?change=7", lector, "")
	if code != 200 || obj["total"].(map[string]any)["total_tokens"] != float64(10) {
		t.Fatalf("de un @N: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", url, ajeno, ""); code != 404 {
		t.Fatalf("de otro dueño: %d", code)
	}
	if code, _, _ := f.send("GET", url+"?days=0", lector, ""); code != 422 {
		t.Fatalf("periodo mal escrito: %d", code)
	}
}

// En un proyecto público, quién gastó, con qué modelo y su tope son de los miembros: sin token y con el de quien no lo es solo
// llega el total del periodo, y de un @N nada.
func TestGastoDeTokensSoloMiembros(t *testing.T) {
	f := setup(t)
	f.a.SetBudgets(&presupuesto.Service{Q: f.q})
	f.projectRole(t, f.pub, f.bot, "contributor")
	ctx := context.Background()
	zoe, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "zoe", DisplayName: "Zoe"})
	if err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	miembro := f.token(t, f.beto, f.beto, authz.ProjectRead)
	ajeno := f.token(t, zoe, zoe, authz.ProjectRead)
	const url = "/api/v1/projects/acme/abierto/token-usage"
	const presu = "/api/v1/projects/acme/abierto/token-budget"
	body := `{"entries":[{"key":"a","day":"` + time.Now().UTC().Format(time.DateOnly) + `","model":"modelo-reservado","input_tokens":10,"change":7}]}`
	if code, obj, _ := f.send("POST", url, bot, body); code != 200 {
		t.Fatalf("anotar: %d %v", code, obj)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO token_budgets (project_id, account_id, period, tokens, since) VALUES ($1, $2, 'day', 987654, now())`, f.pub.ID, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	for who, tok := range map[string]string{"sin token": "", "no miembro": ajeno} {
		code, obj, _ := f.send("GET", url+"?days=7", tok, "")
		if code != 200 || obj["total"].(map[string]any)["total_tokens"] != float64(10) || len(obj["data"].([]any)) != 0 {
			t.Fatalf("%s, periodo: %d %v", who, code, obj)
		}
		code, obj, _ = f.send("GET", url+"?change=7", tok, "")
		if code != 200 || obj["total"].(map[string]any)["total_tokens"] != float64(0) || len(obj["data"].([]any)) != 0 {
			t.Fatalf("%s, de un @N: %d %v", who, code, obj)
		}
		if _, obj, _ := f.send("GET", url+"?days=7", tok, ""); obj["yield"] != nil {
			t.Fatalf("%s no ve cuánto rinde: %v", who, obj["yield"])
		}
		if code, obj, _ := f.send("GET", url+"?format=csv", tok, ""); code != 403 {
			t.Fatalf("%s, CSV: %d %v", who, code, obj)
		}
	}
	if code, obj, _ := f.send("GET", presu, ajeno, ""); code != 200 || len(obj["data"].([]any)) != 0 || obj["remaining"] != nil {
		t.Fatalf("no miembro, presupuesto: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", url+"?days=7", miembro, "")
	if code != 200 || len(obj["data"].([]any)) != 1 || obj["data"].([]any)[0].(map[string]any)["account"] != f.bot.Handle {
		t.Fatalf("miembro, periodo: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", url+"?change=7", miembro, "")
	if code != 200 || len(obj["data"].([]any)) != 1 {
		t.Fatalf("miembro, de un @N: %d %v", code, obj)
	}
	// El @7 no está en el índice del tronco: su gasto no es de un cambio entrado.
	if _, obj, _ = f.send("GET", url+"?days=7", miembro, ""); obj["yield"].(map[string]any)["total"].(map[string]any)["other_change_tokens"] != float64(10) {
		t.Fatalf("miembro, cuánto rinde: %v", obj["yield"])
	}
	if code, obj, _ := f.send("GET", presu, miembro, ""); code != 200 || len(obj["data"].([]any)) != 1 {
		t.Fatalf("miembro, presupuesto: %d %v", code, obj)
	}
}
