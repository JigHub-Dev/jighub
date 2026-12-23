package api_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminal"
)

// jhDe deja a `jh` entrado con ese token (que necesita user.read) contra la API de la prueba y devuelve con qué correr sus órdenes: código de salida y lo
// que escribió (salida y errores juntos).
func jhDe(t *testing.T, base, token string) func(args ...string) (int, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cfg") // jh exige una carpeta que solo abra su dueño
	run := func(stdin string, args ...string) (int, string) {
		var out bytes.Buffer
		code := terminal.Ejecutar(context.Background(), terminal.Entorno{Args: args, Entrada: strings.NewReader(stdin), Salida: &out, Errores: &out,
			Var: func(k string) string {
				if k == "JH_CONFIG" {
					return dir
				}
				return ""
			}, Maquina: "prueba", Sistema: "prueba"})
		return code, out.String()
	}
	if code, out := run(token+"\n", "entrar", base, "--con-token"); code != 0 {
		t.Fatalf("jh entrar: %d %s", code, out)
	}
	return func(args ...string) (int, string) { return run("", args...) }
}

// otroAgente es un agente de beto: de otro dueño que el proyecto privado de la prueba.
func (f *fixture) otroAgente(t *testing.T) string {
	t.Helper()
	bot, err := f.acc.CreateAgent(context.Background(), f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	return f.token(t, bot, f.beto, authz.ProjectRead, authz.ProjectLand, authz.UserRead)
}

// botEnCerrado da al agente de ana ese rol en el proyecto privado.
func (f *fixture) botEnCerrado(t *testing.T, role string) {
	t.Helper()
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) servidor(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(f.h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// jh tronco, verificacion y puedo-entrar: un agente ve lo de los proyectos que su token alcanza; el de otro dueño, nada.
func TestJhTroncoVerificacionYPuedoEntrar(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		switch op {
		case "folders":
			return map[string]any{"project": "cerrado", "tip": 12, "folders": []any{}, "trunk": map[string]any{"tip": 12, "green": 10, "unverified": 2, "incident": map[string]any{"id": 3}}}, ""
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 12, "unverified": 2, "green": map[string]any{"tx": 10, "scope": "affected", "time_ms": 1797865682778},
				"incident": map[string]any{"id": 3, "opened_ms": 1797865682778, "summary": "falla el login", "suspects": []int{11, 12}, "tests": []string{"TestLogin"}}}, ""
		}
		return nil, "InvalidArgument"
	})})
	f.botEnCerrado(t, "contributor")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.UserRead))
	for _, c := range []struct {
		orden string
		tiene []string
	}{
		{"tronco", []string{"tronco @12, rojo", "Verde: @10", "Sin verificar: 2", "incidente abierto"}},
		{"verificacion", []string{"Incidente #3", "@11 @12", "falla el login", "TestLogin", "Verde: @10  affected"}},
		{"puedo-entrar", []string{"Sí: ahora puedes entrar cambios en acme/cerrado."}},
	} {
		code, out := jh(c.orden, "acme/cerrado")
		if code != 0 {
			t.Fatalf("%s: %d %s", c.orden, code, out)
		}
		for _, want := range c.tiene {
			if !strings.Contains(out, want) {
				t.Errorf("%s: falta %q en:\n%s", c.orden, want, out)
			}
		}
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	for _, orden := range []string{"tronco", "verificacion", "puedo-entrar"} {
		if code, out := ajeno(orden, "acme/cerrado"); code != 5 || strings.Contains(out, "login") {
			t.Errorf("%s con un agente de otro dueño: %d %s", orden, code, out)
		}
	}
	// Sin project.land, «puedo-entrar» contesta que no.
	lector := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	if code, out := lector("puedo-entrar", "acme/cerrado"); code != 0 || !strings.Contains(out, "No: ahora no puedes entrar") {
		t.Errorf("sin project.land: %d %s", code, out)
	}
}
