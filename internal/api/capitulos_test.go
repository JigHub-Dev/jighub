package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// historiaDeDosCapitulos deja en cada proyecto 130 cambios partidos por un silencio: un capítulo cerrado de 100 y el de ahora.
// Cada uno de los primeros 100 lleva su propia tarea, para que el material no quepa entero.
func historiaDeDosCapitulos(t *testing.T, f *fixture, projects ...uuid.UUID) {
	t.Helper()
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(string, map[string]any) (any, string) { return map[string]any{"tip": 130}, "" })})
	ctx := context.Background()
	start := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	for _, id := range projects {
		for tx := 1; tx <= 130; tx++ {
			at := start.Add(time.Duration(tx) * time.Minute)
			task := fmt.Sprintf("Tarea número %d de la historia, con un texto largo para que ocupe sitio en el material", tx)
			if tx > 100 {
				at, task = at.Add(6*time.Hour), "Lo de ahora"
			}
			if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index (project_id, tx, parent, kind, agent, motive, task, folder, files, has_notes, landed_at)
				VALUES ($1, $2, $3, 'land', 'ana/bot', 'm', $4, 'c', 1, false, $5)`, id, tx, tx-1, task, at); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `INSERT INTO path_touch (project_id, path, tx, op) VALUES ($1, 'internal/web/a.go', $2, 'modify')`, id, tx); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, 130, 130)`, id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPermisosDeTitulosDeCapitulo(t *testing.T) {
	f := setup(t)
	historiaDeDosCapitulos(t, f, f.priv.ID, f.pub.ID)
	f.projectRole(t, f.priv, f.bot, "contributor")
	writer := []authz.Action{authz.ProjectRead, authz.ProjectLand}
	ana := f.token(t, f.ana, f.ana, writer...)
	bot := f.token(t, f.bot, f.ana, writer...)
	beto := f.token(t, f.beto, f.beto, writer...)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, eva, eva, writer...)
	const priv, pub = "/api/v1/projects/acme/cerrado/chapters", "/api/v1/projects/acme/abierto/chapters"
	const title = `{"es":"Primeros pasos","en":"First steps"}`

	// Ver: quien ve el proyecto. Sin acceso al privado, como si no existiera.
	for _, path := range []string{priv, priv + "/c1"} {
		if code, _, _ := f.send("GET", path, beto, ""); code != 404 {
			t.Errorf("sin acceso %s: %d", path, code)
		}
		if code, _, _ := f.send("GET", path, "", ""); code != 404 {
			t.Errorf("anónimo %s: %d", path, code)
		}
	}
	if code, _, list := f.send("GET", pub, "", ""); code != 200 || len(list) != 2 {
		t.Fatalf("anónimo en el público: %d %d", code, len(list))
	}
	if code, _, list := f.send("GET", priv+"?pending=true", reader, ""); code != 200 || len(list) != 1 {
		t.Fatalf("pendientes (solo el cerrado): %d %v", code, list)
	}
	// Escribir: miembro que puede entrar cambios, con un token que lo lleve.
	for who, token := range map[string]string{"solo lectura": reader, "sin rol en el público": outsider} {
		project := priv
		if who != "solo lectura" {
			project = pub
		}
		if code, _, _ := f.send("PUT", project+"/c1/title", token, title); code != 403 {
			t.Errorf("escribir, %s: %d", who, code)
		}
		if code, _, _ := f.send("DELETE", project+"/c1/title", token, ""); code != 403 {
			t.Errorf("quitar, %s: %d", who, code)
		}
	}
	if code, _, _ := f.send("PUT", priv+"/c1/title", beto, title); code != 404 {
		t.Errorf("escribir sin acceso: %d", code)
	}
	if code, _, _ := f.send("PUT", pub+"/c1/title", "", title); code != 401 {
		t.Errorf("escribir sin token: %d", code)
	}

	// El material tiene tope y dice cuánto queda fuera.
	code, obj, _ := f.send("GET", priv+"/c1", bot, "")
	tasks, _ := obj["tasks"].([]any)
	omitted, _ := obj["tasks_omitted"].(float64)
	raw, _ := json.Marshal(obj)
	if code != 200 || len(tasks) == 0 || omitted == 0 || len(tasks)+int(omitted) != 100 || len(raw) > 11000 {
		t.Errorf("material: %d, %d tareas y %v fuera, %d bytes", code, len(tasks), omitted, len(raw))
	}

	// El capítulo en curso solo si se pide.
	if code, _, _ := f.send("PUT", priv+"/c101/title", bot, title); code != 409 {
		t.Errorf("en curso sin pedirlo: %d", code)
	}
	if code, _, _ := f.send("PUT", priv+"/c101/title", bot, `{"es":"Lo de ahora","en":"What is next","in_progress":true}`); code != 200 {
		t.Errorf("en curso pidiéndolo: %d", code)
	}
	// Para escribir vale solo el identificador del capítulo, no un @N de en medio.
	if code, _, _ := f.send("PUT", priv+"/c50/title", bot, title); code != 409 {
		t.Errorf("de en medio: %d", code)
	}
	for _, bad := range []string{`{"es":"","en":"x"}`, `{"es":"una\ndos","en":"x"}`, `{"es":"` + strings.Repeat("a", 81) + `","en":"x"}`, "{\"es\":\"ab\u202ecd\",\"en\":\"x\"}"} {
		if code, _, _ := f.send("PUT", priv+"/c1/title", bot, bad); code != 422 {
			t.Errorf("%q: %d", bad, code)
		}
	}

	// Un agente escribe; la persona lo cambia y desde entonces ningún agente lo pisa.
	code, obj, _ = f.send("PUT", priv+"/c1/title", bot, title)
	if t1, _ := obj["title"].(map[string]any); code != 200 || t1["es"] != "Primeros pasos" || t1["by_person"] != false || t1["by"] != "claude-ana" || obj["pending"] != false {
		t.Fatalf("título del agente: %d %v", code, obj)
	}
	code, obj, _ = f.send("PUT", priv+"/c1/title", ana, `{"es":"Los cimientos","en":"The foundations","seen_version":1}`)
	if t1, _ := obj["title"].(map[string]any); code != 200 || t1["by_person"] != true || obj["title_version"] != 2.0 {
		t.Fatalf("título de la persona: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/c1/title", ana, `{"es":"Otro","en":"Other","seen_version":1}`); code != 409 || errCode(obj) != "text_changed" {
		t.Errorf("versión vieja: %d %v", code, obj)
	}
	for who, r := range map[string][3]string{
		"agente":                      {"PUT", bot, title},
		"agente con token de persona": {"PUT", ana, `{"es":"x","en":"y","agent":"carril"}`},
		"agente al quitar":            {"DELETE", bot, ""},
	} {
		if code, _, _ := f.send(r[0], priv+"/c1/title", r[1], r[2]); code != 403 {
			t.Errorf("%s sobre el de una persona: %d", who, code)
		}
	}
	// Quitarlo una persona: vuelve el nombre por defecto, no queda pendiente y un agente no lo repone.
	if code, _, _ := f.send("DELETE", priv+"/c1/title", ana, ""); code != 204 {
		t.Fatalf("quitar: %d", code)
	}
	if code, obj, _ := f.send("GET", priv+"/c1", ana, ""); code != 200 || obj["title"] != nil || obj["pending"] != false {
		t.Errorf("quitado: %d %v %v", code, obj["title"], obj["pending"])
	}
	if code, _, _ := f.send("PUT", priv+"/c1/title", bot, title); code != 403 {
		t.Errorf("reponer lo que quitó una persona: %d", code)
	}

	// Las claves se tapan al enseñarlo, también a quien es miembro.
	secret := "ghp_" + strings.Repeat("a1B2c3D4e5F6", 3)
	if code, obj, _ := f.send("PUT", pub+"/c1/title", ana, `{"es":"Clave `+secret+`","en":"Key `+secret+`"}`); code != 200 {
		t.Fatalf("título con clave: %d %v", code, obj)
	}
	for _, token := range []string{ana, ""} {
		_, obj, _ := f.send("GET", pub+"/c1", token, "")
		if raw, _ := json.Marshal(obj); strings.Contains(string(raw), secret) || obj["title"] == nil {
			t.Errorf("la clave sale: %s", raw)
		}
	}
	// Queda en la auditoría.
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action LIKE 'project.chapter_title.%'`).Scan(&n); err != nil || n != 5 {
		t.Errorf("auditoría: %d %v", n, err)
	}
}
