package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// ¿Listo para esta noche?: dice qué lo va a parar, con los agentes de quien pregunta y solo a miembros; por la API y con jh.
func TestEnjambreListo(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ctx := context.Background()
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions)

	ask := func(token string) (map[string]any, []string) {
		t.Helper()
		code, obj, _ := f.send("GET", priv+"/swarm/ready", token, "")
		if code != 200 {
			t.Fatalf("listo: %d %v", code, obj)
		}
		var kinds []string
		for _, x := range obj["items"].([]any) {
			kinds = append(kinds, x.(map[string]any)["kind"].(string))
		}
		return obj, kinds
	}
	has := func(kinds []string, want ...string) {
		t.Helper()
		for _, k := range want {
			if !slices.Contains(kinds, k) {
				t.Errorf("falta %s en %v", k, kinds)
			}
		}
	}

	obj, kinds := ask(ana)
	has(kinds, "red", "queue_empty", "agent_no_token", "no_notice")
	if obj["ready"] != false || obj["agents_checked"] != float64(1) || obj["hours"] != float64(10) {
		t.Errorf("respuesta: %v", obj)
	}

	// Un token que no llega a la mañana y el enjambre parado.
	if _, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.bot, Name: "corto", TTL: time.Hour,
		Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.InsertProjectHalt(ctx, store.InsertProjectHaltParams{ProjectID: f.priv.ID, ByUser: f.ana.ID, Reason: "en bucle",
		At: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	_, kinds = ask(ana)
	has(kinds, "agent_token_expires", "halted")

	// En pausa se dice, aunque authz no le reconozca nada mientras tanto.
	if _, err := f.q.SetAgentPause(ctx, store.SetAgentPauseParams{ID: f.bot.ID, ByUser: f.ana.ID, At: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	_, kinds = ask(ana)
	has(kinds, "agent_paused")
	if slices.Contains(kinds, "agent_no_token") {
		t.Errorf("en pausa no se juzga su token: %v", kinds)
	}

	// Sin account.sessions no se dice nada de sus agentes.
	short := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	obj, kinds = ask(short)
	if obj["agents_skipped"] != true || slices.ContainsFunc(kinds, func(k string) bool { return strings.HasPrefix(k, "agent_") && k != "agent_stuck" }) {
		t.Errorf("sin permiso sobre sus agentes: %v", obj)
	}

	nora, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	fuera := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	for _, c := range []struct {
		name, path, token string
		want              int
	}{{"privado sin acceso", priv, fuera, 404}, {"público sin ser miembro", pub, fuera, 403}, {"sin token", pub, "", 401}} {
		if code, _, _ := f.send("GET", c.path+"/swarm/ready", c.token, ""); code != c.want {
			t.Errorf("%s: %d, quería %d", c.name, code, c.want)
		}
	}
	if code, _, _ := f.send("GET", priv+"/swarm/ready?hours=900", ana, ""); code != 400 {
		t.Errorf("horas de más: %d", code)
	}

	codigo, out := jhDe(t, f.servidor(t), ana)("enjambre", "listo", "acme/cerrado")
	if codigo != 0 || !strings.Contains(out, "LO PARA") || !strings.Contains(out, "en bucle") {
		t.Errorf("jh enjambre listo: %d %s", codigo, out)
	}
}
