package community_test

// El orden y los temas guardados de la galería (gallery_order, gallery_topics) frente a lo que dicen los proyectos.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const enGaleria = `p.visibility = 'public' AND p.jigd_doubt_ms IS NULL AND p.quarantined_at IS NULL AND p.restore_closed_at IS NULL`

// text es el resultado de una consulta como filas de texto.
func (e *env) text(t *testing.T, query string, args ...any) string {
	t.Helper()
	var out string
	if err := e.pool.QueryRow(e.ctx, `SELECT coalesce(string_agg(x::text, E'\n'), '') FROM (`+query+`) x`, args...).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *env) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(e.ctx, query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// gallerySame compara las tablas guardadas y lo que la galería enseña con lo que sale de leer los proyectos.
func (e *env) gallerySame(t *testing.T, step string) {
	t.Helper()
	same := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s: %s\nguardado:\n%s\nde los proyectos:\n%s", step, what, got, want)
		}
	}
	same("gallery_order",
		e.text(t, `SELECT project_id, listed, sunk, score, changed_at, created_at, archived FROM gallery_order ORDER BY project_id`),
		e.text(t, `SELECT p.id, `+enGaleria+`, coalesce(g.sunk, true), coalesce(g.score, 0), g.changed_at, p.created_at, p.archived_at IS NOT NULL
			FROM projects p LEFT JOIN project_gallery g ON g.project_id = p.id ORDER BY p.id`))
	same("gallery_topics",
		e.text(t, `SELECT topic, orgs, projects FROM gallery_topics ORDER BY topic`),
		e.text(t, `SELECT t, count(DISTINCT p.org_id), count(*) FROM projects p, unnest(p.topics) t WHERE `+enGaleria+` GROUP BY t ORDER BY t`))
	for _, sort := range []string{"", community.SortMoving, community.SortNew} {
		for _, noArchived := range []bool{false, true} {
			for _, offset := range []int{0, 2, 100} {
				q := community.GalleryQuery{Sort: sort, NoArchived: noArchived, Limit: 3, Offset: offset}
				cards, total, err := e.svc.Gallery(e.ctx, q)
				if err != nil {
					t.Fatal(err)
				}
				want, wantTotal, err := community.GalleryQueried(e.svc, e.ctx, q)
				if err != nil {
					t.Fatal(err)
				}
				same(fmt.Sprintf("página %+v", q), fmt.Sprint(total, cardIDs(cards)), fmt.Sprint(wantTotal, cardIDs(want)))
			}
		}
	}
	topics, err := e.svc.GalleryTopics(e.ctx, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	want, err := community.GalleryTopicsQueried(e.svc, e.ctx, nil, 3)
	if err != nil {
		t.Fatal(err)
	}
	same("temas", fmt.Sprint(topics), fmt.Sprint(want))
}

func cardIDs(cards []community.GalleryCard) []string {
	out := []string{}
	for _, c := range cards {
		out = append(out, c.Slug)
	}
	return out
}

func (e *env) galleryProject(t *testing.T, org store.Organization, slug, visibility string, topics ...string) store.Project {
	t.Helper()
	p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: org.Slug + "-" + slug, Visibility: visibility})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE projects SET topics = $2 WHERE id = $1`, p.ID, topics)
	return p
}

func (e *env) card(t *testing.T, p store.Project, score float64, sunk bool) {
	t.Helper()
	if err := e.q.UpsertProjectGallery(e.ctx, store.UpsertProjectGalleryParams{ProjectID: p.ID, Score: score, Sunk: sunk}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE project_gallery SET changed_at = now() - make_interval(mins => $2::int) WHERE project_id = $1`, p.ID, int(score))
}

func TestLaGaleriaGuardadaDiceLoMismoQueLosProyectos(t *testing.T) {
	e := newEnv(t)
	otra, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	a := e.galleryProject(t, e.org, "uno", "public", "go", "web", "solo-a")
	b := e.galleryProject(t, e.org, "dos", "public", "go", "cli")
	c := e.galleryProject(t, otra, "tres", "public", "go", "web")
	d := e.galleryProject(t, otra, "cuatro", "public", "rust")
	e.galleryProject(t, otra, "cinco", "private", "secreto", "go")
	e.card(t, a, 5, false)
	e.card(t, b, 9, false)
	e.card(t, c, 7, true)
	e.gallerySame(t, "al empezar")

	step := func(name, query string, args ...any) {
		t.Helper()
		e.exec(t, query, args...)
		e.gallerySame(t, name)
	}
	step("privado", `UPDATE projects SET visibility = 'private' WHERE id = $1`, a.ID)
	if got := e.text(t, `SELECT topic FROM gallery_topics WHERE topic IN ('solo-a', 'secreto')`); got != "" {
		t.Errorf("un tema de solo proyectos que no se enseñan sigue guardado: %q", got)
	}
	step("público otra vez", `UPDATE projects SET visibility = 'public' WHERE id = $1`, a.ID)
	step("en duda sin tocar la visibilidad", `UPDATE projects SET jigd_doubt_ms = 1 WHERE id = $1`, a.ID)
	step("fuera de duda", `UPDATE projects SET jigd_doubt_ms = NULL WHERE id = $1`, a.ID)
	step("cuarentena", `UPDATE projects SET quarantined_at = now() WHERE id = $1`, c.ID)
	step("fuera de cuarentena", `UPDATE projects SET quarantined_at = NULL WHERE id = $1`, c.ID)
	step("cerrado por una copia recuperada", `UPDATE projects SET restore_closed_at = now() WHERE id = $1`, b.ID)
	step("abierto", `UPDATE projects SET restore_closed_at = NULL WHERE id = $1`, b.ID)
	step("archivado", `UPDATE projects SET archived_at = now() WHERE id = $1`, b.ID)
	step("desarchivado", `UPDATE projects SET archived_at = NULL WHERE id = $1`, b.ID)
	step("otros temas", `UPDATE projects SET topics = ARRAY['rust', 'nuevo'] WHERE id = $1`, b.ID)
	step("de organización", `UPDATE projects SET org_id = $2 WHERE id = $1`, d.ID, e.org.ID)
	step("varios a la vez", `UPDATE projects SET topics = topics || ARRAY['todos'] WHERE visibility = 'public'`)
	step("varios borrados de una vez", `DELETE FROM projects WHERE org_id = $1 AND slug IN ('tres', 'cinco')`, otra.ID)
	e.card(t, d, 20, false)
	e.gallerySame(t, "tarjeta nueva")
	e.card(t, d, 1, true)
	e.gallerySame(t, "tarjeta rehecha")
	step("sin tarjeta", `DELETE FROM project_gallery WHERE project_id = $1`, b.ID)
	e.galleryProject(t, e.org, "seis", "public", "go")
	e.gallerySame(t, "proyecto nuevo")
	step("borrado", `DELETE FROM projects WHERE id = $1`, a.ID)
	if got := e.text(t, `SELECT topic FROM gallery_topics WHERE topic = 'solo-a'`); got != "" {
		t.Errorf("el tema del proyecto borrado sigue guardado: %q", got)
	}
}

// Unas tablas atrasadas o mal escritas no enseñan ni cuentan lo que no es público.
func TestLaGaleriaGuardadaAtrasadaNoEnsenaNadaPrivado(t *testing.T) {
	e := newEnv(t)
	hidden := e.galleryProject(t, e.org, "escondido", "private", "secreto")
	e.exec(t, `UPDATE gallery_order SET listed = true, sunk = false, score = 100 WHERE project_id = $1`, hidden.ID)
	e.exec(t, `INSERT INTO gallery_topics (topic, orgs, projects) VALUES ('secreto', 50, 50)`)
	for _, sort := range []string{community.SortMoving, community.SortNew} {
		cards, total, err := e.svc.Gallery(e.ctx, community.GalleryQuery{Sort: sort, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if total != 1 || !slices.Equal(cardIDs(cards), []string{"herramientas"}) {
			t.Errorf("%s: %d %v", sort, total, cardIDs(cards))
		}
	}
	if topics, err := e.svc.GalleryTopics(e.ctx, nil, 10); err != nil || len(topics) != 0 {
		t.Errorf("temas: %v %v", topics, err)
	}
}

// Dos transacciones que cambian a la vez proyectos con el mismo tema: el recuento no se queda atrasado.
func TestDosCambiosALaVezCuentanBienElTema(t *testing.T) {
	e := newEnv(t)
	a := e.galleryProject(t, e.org, "uno", "public", "go")
	b := e.galleryProject(t, e.org, "dos", "public", "go")
	e.galleryProject(t, e.org, "tres", "public", "go")
	const private = `UPDATE projects SET visibility = 'private' WHERE id = $1`
	ctx, cancel := context.WithTimeout(e.ctx, 30*time.Second)
	defer cancel()
	first, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback(ctx) //nolint:errcheck
	if _, err := first.Exec(ctx, private, a.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.pool.Exec(ctx, private, b.ID)
		done <- err
	}()
	// La segunda tiene que estar esperando a la primera antes de confirmarla.
	for waiting := 0; waiting == 0; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-done:
			t.Fatalf("la segunda no esperó: %v", err)
		default:
		}
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	e.gallerySame(t, "tras las dos")
}

// En la nube, quien cambia un proyecto solo ve su organización: el recuento del tema mira todas y el alcance no queda ampliado.
func TestElTemaSeCuentaEnTodasLasOrganizacionesSinAmpliarElAlcance(t *testing.T) {
	e := newEnv(t)
	otra, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	mine := e.galleryProject(t, e.org, "uno", "public", "go")
	e.galleryProject(t, e.org, "dos", "public", "go")
	e.galleryProject(t, otra, "ajeno", "public", "go")
	app := dbtest.CloudPool(t, e.pool)
	ctx := rls.WithOrg(e.ctx, e.org.ID)
	tx, err := app.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE id = $1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	var orgs, projects, foreign int
	if err := tx.QueryRow(ctx, `SELECT orgs, projects FROM gallery_topics WHERE topic = 'go'`).Scan(&orgs, &projects); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM projects WHERE org_id <> $1`, e.org.ID).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if orgs != 2 || projects != 2 || foreign != 0 {
		t.Errorf("tema go: %d organizaciones y %d proyectos (2 y 2); proyectos ajenos a la vista: %d (0)", orgs, projects, foreign)
	}
	// Y la galería, que se pide en mantenimiento, con el rol de la aplicación.
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	cloud := community.New(app, store.New(app))
	all := rls.Maintenance(e.ctx, "prueba")
	cards, total, err := cloud.Gallery(all, community.GalleryQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	topics, err := cloud.GalleryTopics(all, nil, 10)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(cards) != 3 || slices.Contains(cardIDs(cards), "uno") || !slices.Equal(topics, []string{"go"}) {
		t.Errorf("en la nube: %d %v %v", total, cardIDs(cards), topics)
	}
}
