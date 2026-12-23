package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

// Cada uno anota y borra lo suyo; repetir reemplaza; sin permiso o siendo de otro dueño, no.
func TestGastoDeTokensRecibir(t *testing.T) {
	f := setup(t)
	f.botEnCerrado(t, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	lector := f.token(t, f.bot, f.ana, authz.ProjectRead)
	ajeno := f.otroAgente(t)
	const url = "/api/v1/projects/acme/cerrado/token-usage"
	body := func(input string) string {
		return `{"entries":[{"key":"claude-code:a1:2026-12-01:m","day":"2026-12-01","model":"m","input_tokens":` + input + `,"output_tokens":2,"cache_read_tokens":3,"cache_write_tokens":4,"change":7}]}`
	}
	if code, _, _ := f.send("POST", url, lector, body("1")); code != 403 {
		t.Fatalf("sin project.land: %d", code)
	}
	if code, _, _ := f.send("POST", url, ajeno, body("1")); code != 404 {
		t.Fatalf("de otro dueño: %d", code)
	}
	for _, n := range []string{"10", "20"} {
		if code, obj, _ := f.send("POST", url, bot, body(n)); code != 200 || obj["accepted"] != float64(1) {
			t.Fatalf("anotar: %d %v", code, obj)
		}
	}
	var rows, input int64
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*), coalesce(sum(input_tokens), 0) FROM agent_token_usage WHERE account_id = $1`, f.bot.ID).Scan(&rows, &input); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || input != 20 {
		t.Fatalf("repetir reemplaza: %d filas, %d", rows, input)
	}
	for _, bad := range []string{
		body("-1"),
		`{"entries":[]}`,
		`{"entries":[{"key":"k","day":"2026-12-01","model":"un texto libre"}]}`,
		`{"entries":[{"key":"k","day":"2026-12-01","model":"m","task":"ruta/a/un/archivo"}]}`,
		`{"entries":[{"key":"k","day":"ayer","model":"m"}]}`,
	} {
		if code, _, _ := f.send("POST", url, bot, bad); code != 422 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, _ := f.send("DELETE", url, lector, ""); code != 403 {
		t.Fatalf("borrar sin permiso: %d", code)
	}
	if code, _, _ := f.send("DELETE", url, ajeno, ""); code != 404 {
		t.Fatalf("borrar siendo de otro dueño: %d", code)
	}
	// Un agente no resta de lo que cuenta para el presupuesto: ni rebajando una clave ni borrándola.
	if code, _, _ := f.send("POST", url, bot, body("19")); code != 403 {
		t.Fatalf("rebajar: %d", code)
	}
	if code, obj, _ := f.send("POST", url, bot, body("20")); code != 200 {
		t.Fatalf("repetir lo mismo: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", url, bot, ""); code != 403 {
		t.Fatalf("borrar siendo un agente: %d", code)
	}
	persona := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	if code, _, _ := f.send("DELETE", url+"?key=", persona, ""); code != 422 {
		t.Fatalf("clave vacía: %d", code)
	}
	if code, obj, _ := f.send("DELETE", url, persona, ""); code != 200 || obj["deleted"] != float64(1) {
		t.Fatalf("borrar lo de su agente: %d %v", code, obj)
	}
}
