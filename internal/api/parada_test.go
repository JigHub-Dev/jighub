package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/agents/{handle}/halt"] = struct{ api, web string }{"account.sessions", "quien responde por el agente: en la web, al contenerlo desde su informe; reanudar solo está en la web"}
	escrituras["POST /api/v1/projects/{org}/{project}/swarm/halt"] = struct{ api, web string }{"project.settings", "quien gestiona el proyecto, en la pantalla Enjambre; reanudar solo está en la web"}
	escrituras["POST /api/v1/user/agents/halt"] = struct{ api, web string }{"account.sessions", "cada persona, para sus agentes, en Ajustes; reanudar solo está en la web"}
}

// Parar el enjambre: un agente no puede pedirlo y quien no gestiona el proyecto tampoco. Parado, el agente sigue leyendo;
// reanudar pide la sesión de una persona.
func TestPararElEnjambre(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.ProjectSettings)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.ProjectSettings)
	plain := m.token(t, m.olga, m.olga, authz.ProjectRead)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)

	halt := func(token string) (int, map[string]any) {
		code, obj, _ := m.send("POST", "/api/v1/projects/acme/cerrado/swarm/halt", token, `{"reason":"en bucle"}`)
		return code, obj
	}
	for name, token := range map[string]string{"sin el permiso": plain, "sin acceso al privado": beto, "un agente": bot, "sin token": ""} {
		if code, obj := halt(token); code < 400 {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
		if _, err := m.q.GetProjectHalt(ctx, m.priv.ID); err == nil {
			t.Fatalf("%s paró el enjambre", name)
		}
	}
	if code, obj := halt(olga); code != http.StatusOK || obj["halted"] != true {
		t.Fatalf("su dueña: %d %v", code, obj)
	}
	if code, obj := halt(olga); code != http.StatusConflict {
		t.Fatalf("parar dos veces: %d %v", code, obj)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", bot, ""); code != http.StatusOK {
		t.Fatalf("parado no lee: %d", code)
	}

	cur, err := m.q.GetProjectHalt(ctx, m.priv.ID)
	if err != nil || cur.Reason != "en bucle" || cur.ByHandle != m.olga.Handle {
		t.Fatalf("parada sin guardar: %+v %v", cur, err)
	}
	if err := m.acc.ResumeProject(ctx, m.caller(m.beto), m.priv); err == nil {
		t.Fatal("reanudó quien no gestiona el proyecto")
	}
	if err := m.acc.ResumeProject(ctx, m.caller(m.bot), m.priv); err == nil {
		t.Fatal("reanudó un agente")
	}
	if err := m.acc.ResumeProject(ctx, m.caller(m.olga), m.priv); err != nil {
		t.Fatal(err)
	}
}

// Parar a todos mis agentes: solo los míos, solo una persona, y reanudarlos solo con su sesión.
func TestPararMisAgentes(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.AccountSessions)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)

	halt := func(token string) (int, map[string]any) {
		code, obj, _ := m.send("POST", "/api/v1/user/agents/halt", token, `{"reason":"de noche no"}`)
		return code, obj
	}
	halted := func() store.User {
		t.Helper()
		u, err := m.q.GetUser(ctx, m.bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for name, token := range map[string]string{"sin account.sessions": plain, "un agente": bot, "sin token": ""} {
		if code, obj := halt(token); code < 400 || halted().HaltedAt.Valid {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}
	if code, obj := halt(beto); code != http.StatusOK || halted().HaltedAt.Valid {
		t.Fatalf("otra persona paró un agente ajeno: %d %v", code, obj)
	}
	if code, obj := halt(ana); code != http.StatusOK || !halted().HaltedAt.Valid || halted().HaltReason != "de noche no" {
		t.Fatalf("su responsable: %d %v", code, obj)
	}
	if code, _, _ := m.send("GET", "/api/v1/user", bot, ""); code != http.StatusOK {
		t.Fatalf("parado no lee: %d", code)
	}
	if err := m.acc.ResumeAgent(ctx, m.caller(m.beto), halted()); err == nil {
		t.Fatal("otra persona lo reanudó")
	}
	if _, err := m.acc.ResumeAgents(ctx, m.caller(m.ana)); err != nil || halted().HaltedAt.Valid {
		t.Fatalf("reanudar: %v", err)
	}
}

// Parar a un solo agente: las reglas de la parada de todos. Ni un agente (tampoco a sí mismo), ni sin account.sessions, ni
// quien no responde por él.
func TestPararUnAgente(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.AccountSessions)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	path := "/api/v1/agents/" + m.bot.Handle + "/halt"

	halt := func(token string) (int, map[string]any) {
		code, obj, _ := m.send("POST", path, token, `{"reason":"en bucle"}`)
		return code, obj
	}
	halted := func() store.User {
		t.Helper()
		u, err := m.q.GetUser(ctx, m.bot.ID)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	for name, token := range map[string]string{"sin account.sessions": plain, "el propio agente": bot, "otra persona": beto, "sin token": ""} {
		if code, obj := halt(token); code < 400 || halted().HaltedAt.Valid {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}
	if code, obj := halt(ana); code != http.StatusOK || obj["halted"] != true || !halted().HaltedAt.Valid || halted().HaltReason != "en bucle" {
		t.Fatalf("su responsable: %d %v", code, obj)
	}
	if code, obj := halt(ana); code != http.StatusConflict {
		t.Fatalf("parar dos veces: %d %v", code, obj)
	}
}
