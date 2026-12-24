package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// «Retomar» enseña lo de quien pregunta y nada de lo de otro: ni otro agente de la misma persona, ni quien no es miembro.
func TestResumeOnlyOwn(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	writer := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.UserRead}
	ana := f.token(t, f.ana, f.ana, writer...)
	beto := f.token(t, f.beto, f.beto, writer...)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)

	const priv, route = "/api/v1/projects/acme/cerrado", "/api/v1/user/resume"
	for _, title := range []string{"Tarea del bot", "Tarea de otro"} {
		if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"`+title+`"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	for _, n := range []string{"1", "2"} {
		if code, obj, _ := f.send("PUT", priv+"/issues/"+n+"/queue", ana, `{}`); code != 204 {
			t.Fatalf("poner: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(1) {
		t.Fatalf("toma el bot: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", ana, `{"agent":"otro"}`); code != 200 || obj["number"] != float64(2) {
		t.Fatalf("toma el otro: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/questions", bot, `{"question":"¿Pregunta del bot?"}`); code != 201 {
		t.Fatalf("preguntar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/questions", ana, `{"agent":"otro","question":"¿Pregunta de otro?"}`); code != 201 {
		t.Fatalf("preguntar: %d %v", code, obj)
	}

	rows := func(obj map[string]any, key, field string) string {
		list, _ := obj[key].([]any)
		out := make([]string, len(list))
		for k, x := range list {
			out[k], _ = x.(map[string]any)[field].(string)
		}
		return strings.Join(out, "|")
	}
	check := func(what, path, token, agent, titles, questions string) map[string]any {
		t.Helper()
		code, obj, _ := f.send("GET", path, token, "")
		if code != 200 || obj["agent"] != agent {
			t.Fatalf("%s: %d %v", what, code, obj)
		}
		if got := rows(obj, "queue", "title"); got != titles {
			t.Errorf("%s: cola %q", what, got)
		}
		if got := rows(obj, "questions", "question"); got != questions {
			t.Errorf("%s: preguntas %q", what, got)
		}
		return obj
	}
	omitted := func(obj map[string]any) int { list, _ := obj["omitted"].([]any); return len(list) }

	if obj := check("el bot", route, bot, "claude-ana", "Tarea del bot", "¿Pregunta del bot?"); omitted(obj) != 0 {
		t.Errorf("a una cuenta de agente no se le omite nada: %v", obj["omitted"])
	}
	check("su persona por el bot", route+"?agent=claude-ana", ana, "claude-ana", "Tarea del bot", "¿Pregunta del bot?")
	// Un nombre sin cuenta: solo lo suyo, y se dice lo que no se le puede atribuir.
	if obj := check("su persona por el otro", route+"?agent=otro", ana, "otro", "Tarea de otro", "¿Pregunta de otro?"); omitted(obj) != 4 {
		t.Errorf("omitidos: %v", obj["omitted"])
	}
	// Otra persona con el mismo nombre no ve lo de la primera: responde otra, y además el proyecto es privado.
	check("otra persona con ese nombre", route+"?agent=otro", beto, "otro", "", "")
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	check("quien no es miembro", route+"?agent=otro", f.token(t, eva, eva, authz.ProjectRead, authz.UserRead), "otro", "", "")

	// Un agente no pregunta por otro; una persona dice el suyo, que no puede ser el de otra cuenta.
	for _, r := range [][2]string{{route + "?agent=otro", bot}, {route, ana}, {route + "?agent=claude-ana", beto}, {route + "?agent=beto", ana}} {
		if code, obj, _ := f.send("GET", r[0], r[1], ""); code != 422 || errCode(obj) != "invalid_agent" {
			t.Errorf("%s: %d %v", r[0], code, obj)
		}
	}
	if code, _, _ := f.send("GET", route, "", ""); code != 401 {
		t.Errorf("sin cuenta: %d", code)
	}
	if code, _, _ := f.send("GET", route+"?agent=otro", f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 403 {
		t.Errorf("sin user.read: %d", code)
	}
	// Sin rol ya en el proyecto, deja de salir.
	if _, err := f.pool.Exec(context.Background(), "DELETE FROM project_roles WHERE project_id = $1 AND user_id = $2", f.priv.ID, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	check("el bot sin acceso", route, bot, "claude-ana", "", "")
}

// Lo que se guardó antes de tapar las claves al escribir se tapa al retomar.
func TestResumeHidesSecretsAlreadySaved(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/questions", bot, `{"question":"¿Sirve?"}`); code != 201 {
		t.Fatalf("preguntar: %d %v", code, obj)
	}
	clave := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36] // inventada; se arma aquí para no dejarla escrita
	if _, err := f.pool.Exec(context.Background(), "UPDATE agent_questions SET question = $1, fallback = $1, answer = $1", "antes: "+clave); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	list, _ := obj["questions"].([]any)
	if code != 200 || len(list) != 1 {
		t.Fatalf("retomar: %d, %d preguntas", code, len(list))
	}
	q, _ := list[0].(map[string]any)
	for _, k := range []string{"question", "if_no_answer", "answer"} {
		if got, _ := q[k].(string); got == "" || strings.Contains(got, clave[4:20]) {
			t.Errorf("%s sin tapar o vacío", k)
		}
	}
}
