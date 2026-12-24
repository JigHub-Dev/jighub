package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// En qué va cada agente: la línea la ven los miembros como palabra suya, tiene tope de tamaño y de frecuencia, «atascado» sube
// arriba y sale una vez a quien responde por él, y quien no es miembro no ve nada.
func TestEnQueVaCadaAgente(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, jigAtascado)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, conv.New(f.pool, f.q), nil)}) // /user/review-queue
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"

	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead, authz.AccountSessions)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment, authz.UserRead)

	say := func(token, base, body string) (int, map[string]any) {
		code, obj, _ := f.send("POST", base+"/swarm/progress", token, body)
		return code, obj
	}
	if code, obj := say(bot, priv, `{"doing":"voy 3 de 5"}`); code != 200 || obj["agent"] != "claude-ana" || obj["doing"] != "voy 3 de 5" {
		t.Fatalf("decir: %d %v", code, obj)
	}
	if code, obj := say(bot, priv, `{"doing":"voy 3 de 5"}`); code != 200 {
		t.Fatalf("repetir no es un error: %d %v", code, obj)
	}
	if code, obj := say(bot, priv, `{"doing":"probando"}`); code != 429 || errCode(obj) != "rate_limited" {
		t.Fatalf("cambiar enseguida: %d %v", code, obj)
	}
	if code, obj := say(bot, priv, fmt.Sprintf(`{"doing":%q}`, strings.Repeat("a", 101))); code != 422 {
		t.Fatalf("demasiado larga: %d %v", code, obj)
	}
	if code, obj := say(bot, priv, `{"agent":"otro","doing":"x"}`); code < 400 {
		t.Fatalf("un agente habla con su nombre: %d %v", code, obj)
	}
	if code, obj := say(bot, priv, `{"agent":"sub","doing":"x"}`); code != 422 || !strings.Contains(fmt.Sprint(obj), "claude-ana/sub") {
		t.Fatalf("un subagente sin el nombre delante dice cómo se escribe: %d %v", code, obj)
	}
	// Declararse atascado no espera.
	if code, obj := say(bot, priv, `{"doing":"espero la clave","stuck":true}`); code != 200 || obj["stuck"] != true || obj["stuck_since"] == nil {
		t.Fatalf("atascado: %d %v", code, obj)
	}
	if code, obj := say(beto, priv, `{"agent":"uno","doing":"x"}`); code != 404 {
		t.Fatalf("sin acceso al privado: %d %v", code, obj)
	}
	if code, obj := say("", priv, `{"doing":"x"}`); code != 401 {
		t.Fatalf("sin token: %d %v", code, obj)
	}

	code, obj, _ := f.send("GET", priv+"/swarm", ana, "")
	if code != 200 {
		t.Fatalf("enjambre: %d %v", code, obj)
	}
	stuck := obj["stuck"].([]any)
	if len(stuck) < 2 || stuck[0].(map[string]any)["kind"] != "red" || stuck[1].(map[string]any)["kind"] != "agent_stuck" {
		t.Fatalf("atascado va justo después del rojo: %v", stuck)
	}
	first := obj["folders"].([]any)[0].(map[string]any)
	said, _ := first["said"].(map[string]any)
	if first["agent"] != "claude-ana" || said == nil || said["doing"] != "espero la clave" || said["stuck"] != true {
		t.Fatalf("la carpeta de quien está atascado, primero: %v", first)
	}

	// En el público, con un nombre sin carpeta. Quien no es miembro no ve nada de ello.
	if code, obj := say(ana, pub, `{"agent":"portatil","doing":"secreto del equipo","stuck":true}`); code != 200 {
		t.Fatalf("con el token de una persona: %d %v", code, obj)
	}
	nora, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	fuera := f.token(t, nora, nora, authz.ProjectRead, authz.UserRead)
	for name, token := range map[string]string{"anónimo": "", "sin ser miembro": fuera} {
		code, obj, _ := f.send("GET", pub+"/swarm", token, "")
		if code != 200 || strings.Contains(fmt.Sprint(obj), "secreto del equipo") || obj["said"] != nil {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}
	code, obj, _ = f.send("GET", pub+"/swarm", ana, "")
	if code != 200 || !strings.Contains(fmt.Sprint(obj["said"]), "secreto del equipo") {
		t.Fatalf("un miembro lo ve: %d %v", code, obj)
	}

	// «Me toca revisar»: una fila por agente atascado a quien responde por él, aunque lo repita.
	if code, obj := say(bot, priv, `{"doing":"espero la clave","stuck":true}`); code != 200 {
		t.Fatalf("repetir atascado: %d %v", code, obj)
	}
	stuckFor := func(token string) []any {
		t.Helper()
		code, obj, _ := f.send("GET", "/api/v1/user/review-queue?scope=all&only=atascado", token, "")
		if code != 200 {
			t.Fatalf("por revisar: %d %v", code, obj)
		}
		items, _ := obj["items"].([]any)
		return items
	}
	if got := stuckFor(ana); len(got) != 2 {
		t.Fatalf("a quien responde: %v", got)
	}
	if got := stuckFor(beto); len(got) != 0 {
		t.Fatalf("a quien no responde por él: %v", got)
	}

	base := f.servidor(t)
	codigo, out := jhDe(t, base, ana)("enjambre", "acme/cerrado")
	if codigo != 0 || !strings.Contains(out, "dice que está atascado: «espero la clave»") {
		t.Errorf("jh enjambre: %d\n%s", codigo, out)
	}
}

// La línea viaja al renovar un issue tomado: si no se puede guardar, la toma se renueva igual y se dice.
func TestAvanceAlRenovar(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.botEnCerrado(t, "contributor")
	const priv = "/api/v1/projects/acme/cerrado"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/renew", bot, `{"doing":"probando"}`); code != 200 || obj["progress_note"] != nil {
		t.Fatalf("renovar con línea: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/issues/1/queue/renew", bot, `{"doing":"otra"}`)
	if note, _ := obj["progress_note"].(string); code != 200 || !strings.Contains(note, "no se guardó") {
		t.Fatalf("renovar antes de tiempo: %d %v", code, obj)
	}
}
