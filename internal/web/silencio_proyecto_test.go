package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// El silencio de un proyecto frena el correo y el teléfono (salvo las menciones) y ni escribe lo que llega por seguir el
// proyecto en general: anuncios y temas. Lo demás se guarda, pero de la bandeja solo sale la mención (internal/callado).
func TestSilencioDeProyectoYAvisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	p := proyectoJig(t, e)
	e.sql(t, `UPDATE projects SET visibility = 'internal' WHERE id = $1`, p)
	luis := e.addUser(t, "luis", "reader", false)
	e.sql(t, `UPDATE users SET email = 'luis@example.com' WHERE id = $1`, luis.ID)
	e.sessionFor(t, luis.ID)
	deLuis := e.cookie
	const base = "/equipo/jig"
	post := func(cookie *http.Cookie, path string, form url.Values) {
		t.Helper()
		e.cookie = cookie
		if w := e.post(t, base+path, form, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d %s", path, w.Code, body(w))
		}
	}
	open := func(category, title string) {
		t.Helper()
		post(ana, "/discusiones", url.Values{"categoria": {category}, "titulo": {title}, "texto": {"Texto de " + title}})
	}
	ctx := context.Background()
	notices := func() string {
		t.Helper()
		var out string
		if err := e.pool(t).QueryRow(ctx, `SELECT coalesce(string_agg(kind || ':' || subject_kind || '#' || subject_key, ' ' ORDER BY subject_kind, subject_key, kind), '')
			FROM conv_notices WHERE recipient_user_id = $1`, luis.ID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	mail := func() []string {
		t.Helper()
		rows, err := e.q.ListPendingNoticeMail(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			if r.UserID == luis.ID {
				out = append(out, r.Kind)
			}
		}
		slices.Sort(out)
		return out
	}
	phone := func() []string {
		t.Helper()
		rows, err := e.q.ListPushConvNotices(ctx, store.ListPushConvNoticesParams{UserID: luis.ID, MaxRows: 100, Hidden: []uuid.UUID{},
			Kinds: []string{"mention", "reply", "follow_discussion", "announcement"},
			Since: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true},
			Upto:  pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Kind)
		}
		slices.Sort(out)
		return out
	}

	open("general", "Primera") // crea las categorías
	e.sql(t, `INSERT INTO discussion_follows (project_id, user_id, category_id) SELECT $1, $2, id FROM discussion_categories WHERE project_id = $1 AND slug = 'general'`, p, luis.ID)
	e.sql(t, `INSERT INTO org_discussions (org_id, project_id) SELECT org_id, id FROM projects WHERE id = $1`, p)
	e.sql(t, `INSERT INTO follows (follower_id, followee_org_id, announcements) SELECT $2, org_id, true FROM projects WHERE id = $1`, p, luis.ID)
	e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level) VALUES ($1, $2, 'silencio')`, luis.ID, p)

	// Por seguir en general: nada.
	open("general", "Segunda")
	open("anuncios", "Aviso")
	if got := notices(); got != "" {
		t.Fatalf("temas y anuncios con el proyecto en silencio: %s", got)
	}

	// Seguido a mano (discusión e issue), respuesta y mención: quedan guardados.
	post(deLuis, "/discusiones/1/suscripcion", url.Values{"accion": {"suscribir"}})
	post(ana, "/discusiones/1/comentarios", url.Values{"body": {"Novedad"}})
	post(ana, "/issues", url.Values{"titulo": {"Con ruido"}})
	post(deLuis, "/issues/1/suscripcion", url.Values{"accion": {"todo"}})
	post(ana, "/issues/1/comentarios", url.Values{"body": {"Sigue pasando"}})
	post(deLuis, "/discusiones/2/comentarios", url.Values{"body": {"Una duda"}})
	var root string
	if err := e.pool(t).QueryRow(ctx, `SELECT id::text FROM conv_comments WHERE author_id = $1 AND role = 'comment'`, luis.ID).Scan(&root); err != nil {
		t.Fatal(err)
	}
	post(ana, "/discusiones/2/comentarios", url.Values{"body": {"Respondo"}, "thread": {root}})
	post(ana, "/issues/1/comentarios", url.Values{"body": {"@luis mira"}})
	want := "follow_discussion:discussion#1 reply:discussion#2 follow_discussion:issue#1 mention:issue#1"
	if got := notices(); got != want {
		t.Fatalf("bandeja en silencio:\n got %s\nwant %s", got, want)
	}
	if got := mail(); !slices.Equal(got, []string{"mention"}) {
		t.Fatalf("correo en silencio: %v", got)
	}
	if got := phone(); !slices.Equal(got, []string{"mention"}) {
		t.Fatalf("teléfono en silencio: %v", got)
	}

	// Sin el silencio, lo mismo sí sale: las comprobaciones de arriba saben fallar.
	e.sql(t, `DELETE FROM project_subscriptions WHERE user_id = $1`, luis.ID)
	if got := mail(); !slices.Contains(got, "reply") {
		t.Fatalf("correo sin silencio: %v", got)
	}
	if got := phone(); !slices.Contains(got, "reply") {
		t.Fatalf("teléfono sin silencio: %v", got)
	}
	open("general", "Tercera")
	open("anuncios", "Otro aviso")
	if got := notices(); !strings.Contains(got, "discussion#4") || !strings.Contains(got, "announcement:discussion#5") {
		t.Fatalf("temas y anuncios sin silencio: %s", got)
	}
}

// Los resúmenes no nombran nada de un proyecto silenciado, y lo que espera por la persona sigue en Inicio.
func TestSilencioDeProyectoYResumenes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	e.srv.SetMail(true)
	ana := mustUser(t, e, "ana")
	p := proyectoJig(t, e)
	project, err := e.q.GetProjectByID(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID)
	if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: ana.ID, FolloweeUserID: &robot.ID}); err != nil {
		t.Fatal(err)
	}
	landAt(t, e, project, 10, "robot", "ana", "migrar", time.Hour)
	e.sql(t, `INSERT INTO agent_questions (project_id, agent, owner, question, expires_at) VALUES ($1, 'robot', $2, 'Pregunta pendiente', now() + interval '1 day')`, p, ana.ID)
	mute := func() {
		e.sql(t, `INSERT INTO project_subscriptions (user_id, project_id, level) VALUES ($1, $2, 'silencio')
			ON CONFLICT (user_id, project_id) DO UPDATE SET level = 'silencio'`, ana.ID, p)
	}
	daily := func() (string, bool) {
		t.Helper()
		detail, _ := json.Marshal(map[string]any{"hasta": time.Now()})
		_, text, send, err := e.srv.RebuildSummary(ctx, ana.ID, detail)
		if err != nil {
			t.Fatal(err)
		}
		return text, send
	}
	weekly := func(now time.Time) int {
		t.Helper()
		n, err := e.srv.FollowDigestsForTest(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	home := func() string {
		t.Helper()
		return body(e.get(t, "/"))
	}

	if text, send := daily(); !send || !strings.Contains(text, "equipo/jig") {
		t.Fatalf("resumen del día sin silencio: %v %q", send, text)
	}
	if !strings.Contains(home(), "Pregunta pendiente") {
		t.Fatal("la pregunta no está en Inicio: la comprobación de abajo no diría nada")
	}
	mute()
	if text, send := daily(); send || strings.Contains(text, "equipo/jig") {
		t.Fatalf("resumen del día en silencio: %v %q", send, text)
	}
	if n := weekly(time.Now()); n != 0 {
		t.Fatalf("resumen de seguidos en silencio: %d", n)
	}
	if !strings.Contains(home(), "Pregunta pendiente") {
		t.Fatal("silenciar quitó de Inicio lo que espera por la persona")
	}
	e.sql(t, `DELETE FROM project_subscriptions WHERE user_id = $1`, ana.ID)
	if n := weekly(time.Now().AddDate(0, 0, 7)); n != 1 {
		t.Fatalf("resumen de seguidos sin silencio: %d", n)
	}
}
