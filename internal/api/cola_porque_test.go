package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// La cola dice por tarea por qué no se la lleva nadie: el agente se ve a sí mismo; otro miembro, sin nombres.
func TestQueueSaysWhyNobodyTakesIt(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	f.projectRole(t, f.priv, f.beto, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"level":"alto"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	reasons := func(token string) string {
		t.Helper()
		code, obj, list := f.send("GET", priv+"/queue", token, "")
		if code != 200 || len(list) != 1 {
			t.Fatalf("cola: %d %v %v", code, obj, list)
		}
		all, _ := list[0].(map[string]any)["reasons"].([]any)
		var out []string
		for _, x := range all {
			out = append(out, x.(string))
		}
		return strings.Join(out, "\n")
	}
	if got := reasons(bot); !strings.Contains(got, "Ningún agente ha pedido") {
		t.Fatalf("sin quien pida: %q", got)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"level":"bajo"}`); code != 200 || obj["taken"] != false {
		t.Fatalf("no encaja: %d %v", code, obj)
	}
	if got := reasons(bot); !strings.Contains(got, "@claude-ana: el nivel") {
		t.Fatalf("el propio: %q", got)
	}
	got := reasons(beto)
	if !strings.Contains(got, "Un agente de otra persona: el nivel") || strings.Contains(got, "claude-ana") {
		t.Fatalf("ajeno: %q", got)
	}

	// Bloqueada y con el texto cambiado: `waiting` dice lo primero y los motivos, lo demás; también en la ficha y en la cola
	// de todos los proyectos.
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"La que bloquea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", priv+"/issues/1", ana, `{"title":"Tarea cambiada","blocked_by":[2]}`); code != 200 {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	const blocked = "Además: bloqueado por otro issue abierto."
	if got := reasons(beto); !strings.Contains(got, blocked) {
		t.Fatalf("en la cola: %q", got)
	}
	code, obj, _ := f.send("GET", priv+"/issues/1", beto, "")
	row, _ := obj["queue"].(map[string]any)
	if code != 200 || row == nil || !strings.Contains(fmt.Sprint(row["reasons"]), blocked) {
		t.Fatalf("en la ficha: %d %v", code, obj["queue"])
	}
	code, _, list := f.send("GET", "/api/v1/user/queue", beto, "")
	if code != 200 || len(list) != 1 || !strings.Contains(fmt.Sprint(list[0].(map[string]any)["reasons"]), blocked) {
		t.Fatalf("en todas: %d %v", code, list)
	}
}

// De un agente que perdió el acceso al proyecto lo sabe quien responde por él; a los demás no se les cuenta.
func TestQueueSaysTheAgentLostAccess(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := issues.New(f.pool, f.q, c, l)
	lost := false
	svc.QueueAccess = func(_ context.Context, user, _ uuid.UUID) (bool, bool) {
		ok := !lost || user != f.bot.ID
		return ok, ok
	}
	f.a.SetIssues(api.IssueTools{Issues: svc, Conv: c, Labels: l})
	f.projectRole(t, f.priv, f.bot, "contributor")
	f.projectRole(t, f.priv, f.beto, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.AccountSessions)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"level":"alto"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"level":"bajo"}`); code != 200 || obj["taken"] != false {
		t.Fatalf("no encaja: %d %v", code, obj)
	}
	lost = true
	reasons := func(token string) string {
		t.Helper()
		code, obj, list := f.send("GET", priv+"/queue", token, "")
		if code != 200 || len(list) != 1 {
			t.Fatalf("cola: %d %v %v", code, obj, list)
		}
		return fmt.Sprint(list[0].(map[string]any)["reasons"])
	}
	if got := reasons(ana); !strings.Contains(got, "@claude-ana: ") || !strings.Contains(got, "perdió el acceso") {
		t.Fatalf("quien responde: %q", got)
	}
	if got := reasons(beto); strings.Contains(got, "claude-ana") || strings.Contains(got, "perdió") || strings.Contains(got, "otra persona") {
		t.Fatalf("ajeno: %q", got)
	}
}
