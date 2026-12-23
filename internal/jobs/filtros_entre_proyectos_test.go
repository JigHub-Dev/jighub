package jobs

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un padre de un proyecto público con un sub-issue en uno privado, y lo mismo con un bloqueador, cada uno al lado de un gemelo
// sin nada reservado. Quien no lee el privado recibe por los dos exactamente lo mismo y no nota nada cuando lo de dentro cambia
// (ni aviso, ni recuento, ni evento, ni cambio en el issue). A quien sí lo lee no se le da por terminado ni por libre lo que en
// su pantalla no lo está.
func TestAvisosConRelacionesEntreProyectos(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug, visibility string) conv.Project {
		t.Helper()
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: slug}
	}
	user := func(handle, role string) uuid.UUID {
		t.Helper()
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	pub, priv := project("abierto", "public"), project("reservado", "private")
	ana := user("ana", "owner")
	carla := user("carla", "reader") // lee lo público, no lo privado
	dora := user("dora", "owner")    // lee los dos

	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	svc.CanUserRead = func(ctx context.Context, user, project uuid.UUID) bool {
		ok, err := notify.NewReader(q).User(ctx, user, project)
		return ok && err == nil
	}
	c.CanUserRead = svc.CanUserRead
	all := conv.WithReadable(ctx, func(context.Context, uuid.UUID) bool { return true })
	actor := conv.User(ana, "ana")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(p conv.Project, title string) int {
		t.Helper()
		i, err := svc.Create(ctx, p, actor, issues.CreateInput{Title: title})
		must(err)
		return i.Number
	}
	parent, twin := open(pub, "padre"), open(pub, "padre gemelo")
	own, twinOwn := open(pub, "pieza"), open(pub, "pieza gemela")
	waits, twinWaits := open(pub, "espera"), open(pub, "espera gemela")
	blocker := open(pub, "bloqueador propio")
	piece, secret := open(priv, "pieza reservada"), open(priv, "bloqueador reservado")
	must(svc.SetParent(ctx, pub, own, actor, parent))
	must(svc.SetParent(ctx, pub, twinOwn, actor, twin))
	must(svc.Relate(all, pub, parent, actor, issues.RelSubIssue, priv, piece))
	must(svc.AddBlocking(ctx, pub, blocker, actor, waits))
	must(svc.AddBlocking(ctx, pub, blocker, actor, twinWaits))
	must(svc.Relate(all, pub, waits, actor, issues.RelBlockedBy, priv, secret))
	for _, n := range []int{parent, twin, waits, twinWaits} {
		must(svc.Assign(ctx, pub, n, actor, "carla"))
	}
	must(svc.Assign(ctx, pub, parent, actor, "dora"))
	must(svc.Assign(ctx, pub, waits, actor, "dora"))

	for _, who := range []issues.FilterUser{{ID: carla, Name: "carla"}, {ID: dora, Name: "dora"}} {
		for name, search := range map[string]string{"Listos": "is:open hijos:hechos", "Libres": "is:open bloqueado:no"} {
			f, err := svc.CreateFilter(ctx, pub, who, issues.NewFilter{Name: name, Search: search})
			must(err)
			must(svc.SetFilterAlert(ctx, pub, who, f.ID, true))
		}
	}

	strs := func(sql string, args ...any) []string {
		t.Helper()
		rows, err := pool.Query(ctx, sql, args...)
		must(err)
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		must(err)
		return out
	}
	// told es todo lo que le llegó a una cuenta: avisos de la conversación (de ellos salen los correos) y bandeja.
	told := func(user uuid.UUID) []string {
		t.Helper()
		return strs(`SELECT kind || ' #' || subject_key || ' ' || excerpt FROM conv_notices WHERE recipient_user_id = $1 AND kind IN ('subs_done', 'unblocked')
			UNION ALL SELECT title FROM notifications WHERE user_id = $1 ORDER BY 1`, user)
	}
	// seen es lo guardado para todos en el proyecto público.
	seen := func() []string {
		t.Helper()
		return append(strs(`SELECT subject_key || ' ' || kind || ' ' || data::text FROM conv_events WHERE project_id = $1 ORDER BY id`, pub.ID),
			strs(`SELECT number::text || ' ' || state || ' ' || updated_at::text FROM issues WHERE project_id = $1 ORDER BY number`, pub.ID)...)
	}
	hub := notify.New(q, nil, nil)
	now := time.Now()
	pass := func(after time.Duration) {
		t.Helper()
		now = now.Add(after)
		if _, err := FilterAlerts(ctx, pool, q, hub, now); err != nil {
			t.Fatal(err)
		}
	}
	has := func(got []string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("falta %q en %q", w, got)
			}
		}
	}
	pass(6 * time.Minute)
	if got := append(told(carla), told(dora)...); len(got) != 0 {
		t.Fatalf("al encender no se avisa lo que había: %q", got)
	}

	for _, n := range []int{own, twinOwn, blocker} {
		must(svc.Close(ctx, pub, n, actor, issues.Resolved, 0))
	}
	pass(6 * time.Minute)
	// Carla: por los dos lo mismo, como si lo reservado no existiera.
	carlas := []string{
		"2 issues nuevos en el filtro «Libres»: #5, #6",
		"2 issues nuevos en el filtro «Listos»: #1, #2",
		"subs_done #1 padre (cerrado el último sub-issue, #3)",
		"subs_done #2 padre gemelo (cerrado el último sub-issue, #4)",
		"unblocked #5 espera (ya no lo bloquea #7)",
		"unblocked #6 espera gemela (ya no lo bloquea #7)",
	}
	before := told(carla)
	if !slices.Equal(slices.Sorted(slices.Values(before)), carlas) {
		t.Fatalf("carla: %q", before)
	}
	// Dora: el gemelo sí; lo que aún espera a lo reservado, no.
	doras := told(dora)
	if want := []string{"1 issue nuevo en el filtro «Libres»: #6", "1 issue nuevo en el filtro «Listos»: #2"}; !slices.Equal(slices.Sorted(slices.Values(doras)), want) {
		t.Fatalf("dora, con lo reservado abierto: %q", doras)
	}

	public := seen()
	must(svc.Close(all, priv, piece, actor, issues.Resolved, 0))
	must(svc.Close(all, priv, secret, actor, issues.Resolved, 0))
	pass(2 * time.Hour)
	if got := told(carla); !slices.Equal(got, before) {
		t.Errorf("carla notó algo de lo reservado: %q, antes %q", got, before)
	}
	if got := seen(); !slices.Equal(got, public) {
		t.Errorf("lo reservado dejó rastro en el proyecto público: %q, antes %q", got, public)
	}
	has(told(dora),
		"1 issue nuevo en el filtro «Libres»: #5",
		"1 issue nuevo en el filtro «Listos»: #1",
		"subs_done #1 padre (cerrados todos sus sub-issues)",
		"unblocked #5 espera (ya no está bloqueado)")
}
