package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Primeros pasos: cada paso se marca con un dato real de la cuenta, y el aviso de Para mirar solo sale a una cuenta nueva y sin actividad.
func TestBienvenidaYAviso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	// Sin cuenta pide entrar.
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "dueno", DisplayName: "Dueño"}); err != nil {
		t.Fatal(err)
	}
	if w := e.get(t, "/bienvenida"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/entrar" {
		t.Fatalf("/bienvenida sin cuenta: %d %s", w.Code, w.Header().Get("Location"))
	}

	// Una cuenta nueva sin nada: ningún paso hecho.
	luz, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luz", DisplayName: "Luz"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, luz.ID)
	b := expect(t, e.get(t, "/bienvenida"), 200, "Primeros pasos", "mascota mascota-bienvenida", "0 de 8", "Registra una passkey", "Añadir una passkey", `href="/ajustes/seguridad"`,
		"Cuenta quién eres", "Destaca un proyecto", "Observa un proyecto", "Crea un agente", "Crea un token", "Usa el token", "Entra tu primer cambio",
		"Se marca cuando tu cuenta tiene al menos una passkey")
	if strings.Contains(b, "Hecho") {
		t.Errorf("sin actividad ningún paso está hecho")
	}

	// El aviso de Para mirar aparece a una cuenta nueva sin actividad.
	expect(t, e.get(t, "/para-mirar"), 200, "Tu cuenta es nueva", "Ver los primeros pasos", `action="/bienvenida/ocultar"`)

	// Datos reales: passkey, perfil, estrella.
	pool := e.pool(t)
	if _, err := pool.Exec(ctx, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x0102'::bytea, $1, 'llave', '{}')`, luz.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET bio = 'Reviso diffs' WHERE id = $1`, luz.ID); err != nil {
		t.Fatal(err)
	}
	b = expect(t, e.get(t, "/bienvenida"), 200, "2 de 8")
	if strings.Count(b, `class="pill`) < 2 && strings.Count(b, "Hecho") < 2 {
		t.Errorf("dos pasos deberían figurar hechos: %.300s", b)
	}
	if strings.Contains(b, "Añadir una passkey") || strings.Contains(b, "Editar el perfil") {
		t.Errorf("un paso hecho ya no ofrece su acción")
	}
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	// Con passkey y perfil el aviso sigue (no hay actividad). Una estrella lo apaga y marca el paso.
	expect(t, e.get(t, "/para-mirar"), 200, "Tu cuenta es nueva")
	if _, err := pool.Exec(ctx, `INSERT INTO stars (user_id, project_id) VALUES ($1, $2)`, luz.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/bienvenida"), 200, "3 de 8")
	if b := body(e.get(t, "/para-mirar")); strings.Contains(b, "Tu cuenta es nueva") {
		t.Errorf("con actividad el aviso desaparece")
	}

	// Un agente, un token vigente y su uso marcan los pasos de trabajar con jig.
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "luz-bot", DisplayName: "luz-bot", ResponsibleUserID: &luz.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, expires_at, last_used_at)
		VALUES ($1, 'ci', 'jh_agt_ab', '\x01'::bytea, '{project.read}', $2, now() + interval '10 days', now())`, bot.ID, luz.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/bienvenida"), 200, "6 de 8")
	// Un token vencido o revocado no cuenta.
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE user_id = $1`, bot.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/bienvenida"), 200, "5 de 8") // el agente y el uso del token siguen contando; el token vigente no

	// Dos cuentas no comparten pasos: otra persona empieza de cero.
	otra, _ := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "mar", DisplayName: "Mar"})
	e.sessionFor(t, otra.ID)
	expect(t, e.get(t, "/bienvenida"), 200, "0 de 8")

	// «Ahora no» deja una cookie y el aviso no vuelve en ese navegador.
	rec := e.post(t, "/bienvenida/ocultar", url.Values{}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/para-mirar" {
		t.Fatalf("ocultar: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	var hide *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "jighub_bienvenida" {
			hide = c
		}
	}
	if hide == nil {
		t.Fatal("ocultar no dejó la cookie")
	}
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/para-mirar", nil)
	r.AddCookie(e.cookie)
	r.AddCookie(hide)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "Tu cuenta es nueva") {
		t.Errorf("con la cookie el aviso no sale: %d", w.Code)
	}
	expect(t, e.get(t, "/para-mirar"), 200, "Tu cuenta es nueva") // sin la cookie, sí
}

// Quien es dueña de una organización (quien instala jighub lo es) ve además la invitación al equipo y, con las carpetas de jig,
// el primer proyecto; con otra persona dentro, la invitación queda hecha.
func TestBienvenidaDeQuienEsDuena(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	b := expect(t, e.get(t, "/bienvenida"), 200, "Tu equipo", "Invita a tu equipo", `href="/orgs/equipo/miembros"`, "Crea un proyecto")
	if !strings.Contains(b, ">Invitar</a>") {
		t.Error("sola en la organización, se ofrece invitar")
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	leo, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "leo", DisplayName: "Leo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: leo.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, "/bienvenida")); strings.Contains(b, ">Invitar</a>") {
		t.Error("con otra persona dentro, el paso queda hecho")
	}
	// Quien no es dueña de ninguna no ve el grupo.
	e.sessionFor(t, leo.ID)
	if b := body(e.get(t, "/bienvenida")); strings.Contains(b, "Invita a tu equipo") {
		t.Error("a quien no es dueña no se le pide invitar")
	}
}
