package web_test

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Los avisos repiten en su consulta la condición de jighub_asunto_abierto y jighub_enlace_abierto en vez de llamarlas por
// fila: con cada sección apagada deben esconder lo mismo que las funciones.
func TestAvisosDeSeccionesApagadas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana, err := e.q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, href := range []string{"issues/1", "hitos/1", "discusiones/1", "wiki/Inicio", "wikinoes", "cambio/1"} {
		e.sql(t, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href, saved_at)
			VALUES ($1, $2, 'mention', 'inmediata', $3, $3, '/equipo/jig/' || $3, now())`, ana.ID, p.ID, href)
	}
	// Sin proyecto no hay sección que apagar, aunque la dirección lo parezca.
	e.sql(t, `INSERT INTO notifications (user_id, kind, urgency, subject, title, href, saved_at)
		VALUES ($1, 'mention', 'inmediata', 'suelto', 'suelto', '/equipo/jig/issues/9', now())`, ana.ID)
	for _, kind := range []string{"issue", "discussion", "wiki", "proposal"} {
		e.sql(t, `INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt, saved_at)
			VALUES ($1, $2, 'mention', $3, '1', 'leo', $3, now())`, ana.ID, p.ID, kind)
	}
	since := pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}
	until := pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}

	// ven son los avisos que da cada consulta, por su nombre.
	ven := func() map[string]string {
		t.Helper()
		out := map[string][]string{}
		saved, err := e.q.ListSavedInbox(ctx, ana.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range saved {
			out["guardados"] = append(out["guardados"], n.Subject)
		}
		since1, err := e.q.ListNotificationsSince(ctx, store.ListNotificationsSinceParams{UserID: ana.ID, Since: since, Until: until, MaxRows: math.MaxInt16})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range since1 {
			out["desde"] = append(out["desde"], n.Title)
		}
		notices, err := e.q.ListSavedNotices(ctx, &ana.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range notices {
			out["menciones guardadas"] = append(out["menciones guardadas"], n.SubjectKind)
		}
		since2, err := e.q.ListNoticesSince(ctx, store.ListNoticesSinceParams{UserID: ana.ID, Since: since, AfterID: uuid.Nil, Until: until, MaxRows: math.MaxInt16})
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range since2 {
			out["menciones desde"] = append(out["menciones desde"], n.SubjectKind)
		}
		joined := map[string]string{}
		for k, v := range out {
			slices.Sort(v)
			joined[k] = strings.Join(v, " ")
		}
		return joined
	}
	comprueba := func(que, avisos, menciones string) {
		t.Helper()
		got := ven()
		for consulta, want := range map[string]string{"guardados": avisos, "desde": avisos, "menciones guardadas": menciones, "menciones desde": menciones} {
			if got[consulta] != want {
				t.Errorf("%s, %s: %q; quería %q", que, consulta, got[consulta], want)
			}
		}
	}

	comprueba("todo encendido", "cambio/1 discusiones/1 hitos/1 issues/1 suelto wiki/Inicio wikinoes", "discussion issue proposal wiki")
	e.sql(t, `UPDATE projects SET issues_off = true WHERE id = $1`, p.ID)
	comprueba("sin issues", "cambio/1 discusiones/1 suelto wiki/Inicio wikinoes", "discussion proposal wiki")
	e.sql(t, `UPDATE projects SET wiki_off = true WHERE id = $1`, p.ID)
	comprueba("sin wiki", "cambio/1 discusiones/1 suelto wikinoes", "discussion proposal")
	e.sql(t, `UPDATE projects SET discussions_on = false WHERE id = $1`, p.ID)
	comprueba("sin discusiones", "cambio/1 suelto wikinoes", "proposal")
}

// Se pintan 25 filas; el resto llega con «Ver más», que es un enlace y funciona sin JavaScript. El elegido se pinta siempre.
func TestAvisosDeVeinticincoEnVeinticinco(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana, err := e.q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name, excerpt, created_at)
		SELECT $1, $2, 'mention', 'issue', n::text, 'leo', 'aviso ' || n, now() - n * interval '1 minute' FROM generate_series(1, 40) n`, ana.ID, p.ID)
	filas := func(body string) int { return strings.Count(body, "data-fila") }
	b := expect(t, e.get(t, "/avisos"), 200, "Ver más (quedan 15)", `href="/avisos?`, "ver=50")
	if got := filas(b); got != 25 {
		t.Errorf("se pintan %d filas, no 25", got)
	}
	if got := filas(expect(t, e.get(t, "/avisos?ver=50"), 200)); got != 40 {
		t.Errorf("con ver=50 se pintan %d filas, no 40", got)
	}
	var last string
	if err := e.pool(t).QueryRow(ctx, `SELECT 'm' || id::text FROM conv_notices WHERE subject_key = '33' AND recipient_user_id = $1`, ana.ID).Scan(&last); err != nil {
		t.Fatal(err)
	}
	if got := filas(expect(t, e.get(t, "/avisos?n="+last), 200, `id="fila-`+last+`"`)); got != 33 {
		t.Errorf("hasta el elegido son %d filas, no 33", got)
	}
}
