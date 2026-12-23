package conv_test

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Las citas con la RLS puesta, como en la nube: el rol de la aplicación, sin BYPASSRLS, y cada petición con la organización de lo
// que pide. Dos organizaciones, cada una con un proyecto público y otro privado, que se citan todos con todos. Nadie lee ni
// cuenta una cita desde algo que no puede abrir, y ninguna organización escribe las de otra.
func TestCitasConRLS(t *testing.T) {
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	bg := context.Background()
	q, aq := store.New(admin), store.New(db.Joined{Pool: app}) // como lo arma el servidor
	az, svc := authz.New(aq), conv.New(app, aq)
	if err := rls.VerifyRole(bg, app); err != nil { // sin superusuario ni BYPASSRLS
		t.Fatal(err)
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	orgs := map[string]store.Organization{}
	for _, slug := range []string{"norte", "sur", "este"} {
		o, err := q.UpsertOrg(bg, store.UpsertOrgParams{Slug: slug, Name: slug})
		check(err)
		orgs[slug] = o
	}
	norte, sur, este := orgs["norte"].ID, orgs["sur"].ID, orgs["este"].ID
	var projects []conv.Project
	byName := map[string]conv.Project{}
	for _, d := range [][3]string{{"norte", "plaza", "public"}, {"norte", "bodega", "private"}, {"sur", "muelle", "public"}, {"sur", "faro", "private"}} {
		p, err := q.EnsureProject(bg, store.EnsureProjectParams{OrgID: orgs[d[0]].ID, Slug: d[1], Name: d[1], JigdProject: d[1], Visibility: d[2]})
		check(err)
		for tx := int64(1); tx <= 3; tx++ {
			check(q.UpsertTrunkRecord(bg, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "robot",
				Motive: "motivo", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}))
		}
		cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: d[0], Slug: d[1]}
		projects, byName[d[1]] = append(projects, cp), cp
	}
	plaza, bodega, muelle, faro := byName["plaza"], byName["bodega"], byName["muelle"], byName["faro"]

	users := map[string]store.User{}
	for _, h := range []string{"nora", "saul", "ambos", "robot"} {
		u, err := q.CreateUser(bg, store.CreateUserParams{Handle: h, DisplayName: h})
		check(err)
		users[h] = u
	}
	_, err := admin.Exec(bg, "UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2", users["nora"].ID, users["robot"].ID)
	check(err)
	users["robot"], err = q.GetUser(bg, users["robot"].ID)
	check(err)
	for _, m := range []struct {
		org        uuid.UUID
		user, role string
	}{{norte, "nora", "owner"}, {sur, "saul", "owner"}, {norte, "ambos", "owner"}, {sur, "ambos", "owner"}, {norte, "robot", "contributor"}} {
		check(q.UpsertOrgMember(bg, store.UpsertOrgMemberParams{OrgID: m.org, UserID: users[m.user].ID, Role: m.role}))
	}
	robot := users["robot"].ID
	check(q.SetProjectUserRole(bg, store.SetProjectUserRoleParams{OrgID: norte, ProjectID: bodega.ID, UserID: &robot, Role: "maintainer"}))

	viewers := []struct {
		name  string
		actor authz.Actor
		sees  []string
	}{
		{"nora", authz.ActorOf(users["nora"]), []string{"plaza", "bodega", "muelle"}},
		{"saul", authz.ActorOf(users["saul"]), []string{"plaza", "muelle", "faro"}},
		{"ambos", authz.ActorOf(users["ambos"]), []string{"plaza", "bodega", "muelle", "faro"}},
		{"robot", authz.ActorOf(users["robot"]), []string{"plaza", "bodega", "muelle"}},
		{"sin cuenta", authz.Anonymous(), []string{"plaza", "muelle"}},
	}
	read := func(a authz.Actor) conv.ReadFunc {
		return func(ctx context.Context, id uuid.UUID) bool {
			p, err := aq.ProjectByID(ctx, id)
			return err == nil && az.Can(ctx, a, authz.ProjectRead, authz.ProjectRes(p))
		}
	}
	// as es la petición de a sobre algo de p: su organización en el contexto y lo que a puede leer.
	as := func(a authz.Actor, p conv.Project) context.Context {
		return conv.WithReadable(rls.WithOrg(bg, p.OrgID), read(a))
	}
	land := func(p conv.Project, tx int) conv.Subject {
		return conv.Subject{Project: p, Kind: "land", Key: strconv.Itoa(tx)}
	}
	writer := authz.ActorOf(users["ambos"])
	ambos := conv.User(users["ambos"].ID, "ambos")

	// Cada proyecto cita a los otros tres desde un comentario de su @2, escrito por la app.
	comments := map[[2]string]uuid.UUID{}
	for _, from := range projects {
		for _, to := range projects {
			if from.ID == to.ID {
				continue
			}
			c, err := svc.AddComment(as(writer, from), land(from, 2), ambos, conv.CommentInput{Body: "ver " + to.OrgSlug + "/" + to.Slug + "@1"})
			check(err)
			comments[[2]string{from.Slug, to.Slug}] = c.ID
		}
	}
	count := func(ctx context.Context, sql string, args ...any) (n int) {
		t.Helper()
		check(app.QueryRow(ctx, sql, args...).Scan(&n))
		return n
	}
	truth := func(sql string, args ...any) (n int) {
		t.Helper()
		check(admin.QueryRow(bg, sql, args...).Scan(&n))
		return n
	}
	if n := truth(`SELECT count(*) FROM conv_refs r JOIN projects s ON s.id = r.project_id JOIN projects d ON d.id = r.target_project_id
		WHERE r.org_id = s.org_id AND r.target_org_id = d.org_id`); n != 12 {
		t.Fatalf("la app guardó %d citas con su organización de origen y de destino, y eran 12", n)
	}
	// Muchas desde el privado de norte al público de sur: quien no lee bodega no las cuenta ni ve que haya más.
	for i := range 40 {
		check(q.InsertRef(bg, store.InsertRefParams{ProjectID: bodega.ID, SourceKind: "land", SourceKey: strconv.Itoa(100 + i),
			TargetProjectID: muelle.ID, TargetKind: "land", TargetKey: "1"}))
	}

	source := func(href string) string {
		s := strings.Split(href, "/")
		if len(s) < 3 {
			return href
		}
		return s[2]
	}
	for _, v := range viewers {
		sees := map[string]bool{}
		for _, s := range v.sees {
			sees[s] = true
		}
		for _, p := range projects { // las filas de arriba dicen lo que authz decide: si no, la prueba no prueba nada
			if got := read(v.actor)(rls.WithOrg(bg, p.OrgID), p.ID); got != sees[p.Slug] {
				t.Fatalf("%s lee %s: %v", v.name, p.Slug, got)
			}
		}
		for _, to := range projects {
			if !sees[to.Slug] {
				continue
			}
			want, n := map[string]bool{}, 0
			for _, from := range projects {
				if from.ID != to.ID && sees[from.Slug] {
					want[from.Slug], n = true, n+1
				}
			}
			many := to.ID == muelle.ID && sees["bodega"]
			total := n
			if many {
				total += 40
			}
			ctx := as(v.actor, to)
			list, err := svc.CitedBy(ctx, land(to, 1))
			check(err)
			got := map[string]bool{}
			for _, b := range list {
				got[source(b.Href)] = true
			}
			if len(list) != total || !maps.Equal(got, want) {
				t.Errorf("%s, citas a %s: %d %v; se esperaban %d %v", v.name, to.Slug, len(list), got, total, want)
			}
			cv, err := svc.Load(ctx, land(to, 1), conv.Viewer{})
			check(err)
			backs := 0
			for _, en := range cv.Entries {
				if en.Back != nil {
					backs++
					if !want[source(en.Back.Href)] {
						t.Errorf("%s ve en %s una cita desde %s", v.name, to.Slug, en.Back.Href)
					}
				}
			}
			if backs != total {
				t.Errorf("%s, conversación de %s: %d citas de %d", v.name, to.Slug, backs, total)
			}
			page, err := svc.LoadPage(ctx, land(to, 1), conv.Viewer{}, conv.PageRequest{})
			check(err)
			shown, more := 0, false
			for _, en := range page.Entries {
				if en.Back != nil {
					shown++
					if !want[source(en.Back.Href)] {
						t.Errorf("%s ve en la página de %s una cita desde %s", v.name, to.Slug, en.Back.Href)
					}
				}
				more = more || en.More != nil
			}
			if more != many || !many && shown != n {
				t.Errorf("%s, página de %s: %d citas, hueco %v", v.name, to.Slug, shown, more)
			}
		}
		// Al otro lado: el texto que cita solo enlaza lo que quien mira puede abrir.
		for _, from := range projects {
			if !sees[from.Slug] {
				continue
			}
			cv, err := svc.Load(as(v.actor, from), land(from, 2), conv.Viewer{})
			check(err)
			var html strings.Builder
			for _, en := range cv.Entries {
				if en.Thread != nil {
					html.WriteString(en.Thread.Root.HTML)
				}
			}
			for _, to := range projects {
				if from.ID == to.ID {
					continue
				}
				if linked := strings.Contains(html.String(), `href="/`+to.OrgSlug+"/"+to.Slug+`/cambio/1"`); linked != sees[to.Slug] {
					t.Errorf("%s en %s: enlace a %s %v", v.name, from.Slug, to.Slug, linked)
				}
			}
		}
	}

	// Lo oculto en un proyecto de norte no se ve desde sur.
	if _, _, err := svc.HideComment(as(writer, plaza), comments[[2]string{"plaza", "muelle"}], ambos, "spam"); err != nil {
		t.Fatal(err)
	}
	anon, err := svc.CitedBy(as(authz.Anonymous(), muelle), land(muelle, 1))
	check(err)
	if len(anon) != 0 {
		t.Errorf("sin cuenta, tras ocultar la única cita que leía: %+v", anon)
	}

	// El motivo de un cambio cita en otra organización solo lo público.
	check(svc.SyncSourceRefs(as(writer, bodega), land(bodega, 3), "como en sur/muelle@3 y sur/faro@3"))
	if pub, total := truth("SELECT count(*) FROM conv_refs WHERE project_id = $1 AND source_key = '3' AND target_project_id = $2 AND target_org_id = $3", bodega.ID, muelle.ID, sur),
		truth("SELECT count(*) FROM conv_refs WHERE project_id = $1 AND source_key = '3'", bodega.ID); pub != 1 || total != 1 {
		t.Errorf("citas del motivo: %d al público de %d", pub, total)
	}

	// Las filas: cada organización ve las suyas y las que la citan; sin organización, ninguna.
	for _, scope := range [][]uuid.UUID{{}, {norte}, {sur}, {este}, {norte, sur}} {
		want := truth("SELECT count(*) FROM conv_refs WHERE org_id = ANY($1) OR target_org_id = ANY($1)", scope)
		if got := count(rls.WithOrgs(bg, scope...), "SELECT count(*) FROM conv_refs"); got != want {
			t.Errorf("contexto %v: %d filas, se esperaban %d", scope, got, want)
		}
	}
	// La citada lee la fila, pero ni la cambia ni la borra; una tercera y un contexto vacío, tampoco.
	for _, ctx := range []context.Context{rls.WithOrg(bg, sur), rls.WithOrg(bg, este), rls.WithOrgs(bg)} {
		for _, sql := range []string{
			"UPDATE conv_refs SET target_key = '9' WHERE org_id = $1", "DELETE FROM conv_refs WHERE org_id = $1",
		} {
			tag, err := app.Exec(ctx, sql, norte)
			check(err)
			if tag.RowsAffected() != 0 {
				t.Errorf("%v tocó %d filas de norte: %s", rls.From(ctx).Orgs(), tag.RowsAffected(), sql)
			}
		}
		if n := count(ctx, "SELECT count(*) FROM (SELECT 1 FROM conv_refs WHERE org_id = $1 FOR UPDATE) x", norte); n != 0 {
			t.Errorf("%v bloquea %d filas de norte", rls.From(ctx).Orgs(), n)
		}
	}
	// Sin condición, escribir solo alcanza lo propio.
	own := truth("SELECT count(*) FROM conv_refs WHERE org_id = $1", sur)
	tx, err := app.Begin(rls.WithOrg(bg, sur))
	check(err)
	for _, sql := range []string{"UPDATE conv_refs SET created_at = created_at", "DELETE FROM conv_refs"} {
		tag, err := tx.Exec(bg, sql)
		check(err)
		if int(tag.RowsAffected()) != own {
			t.Errorf("sur alcanza %d filas y son suyas %d: %s", tag.RowsAffected(), own, sql)
		}
	}
	check(tx.Rollback(bg))

	refused := func(err error) bool {
		var pg *pgconn.PgError
		return errors.As(err, &pg) && (pg.Code == "42501" || pg.Code == "23503")
	}
	// Nadie planta una cita como si saliera de un proyecto de otra organización, diga la organización que diga.
	for _, ctx := range []context.Context{rls.WithOrg(bg, sur), rls.WithOrg(bg, este), rls.WithOrgs(bg)} {
		for _, org := range []uuid.UUID{norte, sur} {
			_, err := app.Exec(ctx, `INSERT INTO conv_refs (project_id, source_kind, source_key, target_project_id, target_kind, target_key, target_org_id, org_id)
				VALUES ($1, 'land', '9', $2, 'land', '1', $3, $4)`, plaza.ID, muelle.ID, sur, org)
			if !refused(err) {
				t.Errorf("%v plantó una cita desde norte: %v", rls.From(ctx).Orgs(), err)
			}
		}
	}
	var forged uuid.UUID
	check(app.QueryRow(rls.WithOrg(bg, norte), `INSERT INTO conv_refs (project_id, source_kind, source_key, target_project_id, target_kind, target_key, org_id)
		VALUES ($1, 'land', '9', $2, 'land', '1', $3) RETURNING org_id`, plaza.ID, muelle.ID, sur).Scan(&forged))
	if forged != norte {
		t.Errorf("la fila es de quien cita, no de quien diga: %v", forged)
	}
	// Ni convierte una suya en una de otra organización.
	_, err = app.Exec(rls.WithOrg(bg, norte), "UPDATE conv_refs SET project_id = $1 WHERE project_id = $2 AND source_key = '9'", faro.ID, plaza.ID)
	if !refused(err) {
		t.Errorf("norte puso una cita suya como hecha desde un proyecto de sur: %v", err)
	}
	var kept uuid.UUID // el disparador repone la organización del proyecto
	err = app.QueryRow(rls.WithOrg(bg, norte), "UPDATE conv_refs SET org_id = $1 WHERE project_id = $2 AND source_key = '9' RETURNING org_id", sur, plaza.ID).Scan(&kept)
	if !refused(err) && (err != nil || kept != norte) {
		t.Errorf("norte pasó una cita suya a sur: %v %v", kept, err)
	}

	// El proyecto citado cambia de organización: la nueva ve quién lo cita y la de antes deja de verlo.
	_, err = app.Exec(rls.Maintenance(bg, "prueba: traspaso"), "SELECT jighub_traspasar_proyecto($1, $2, $3, $4)", muelle.ID, sur, este, users["ambos"].ID)
	check(err)
	if n := truth("SELECT count(*) FROM conv_refs WHERE target_project_id = $1 AND target_org_id <> $2", muelle.ID, este); n != 0 {
		t.Errorf("%d citas siguen apuntando a la organización de antes", n)
	}
	if n := truth("SELECT count(*) FROM conv_refs WHERE project_id = $1 AND org_id <> $2", muelle.ID, este); n != 0 {
		t.Errorf("%d citas hechas desde el proyecto traspasado siguen en la organización de antes", n)
	}
	from := "SELECT count(*) FROM conv_refs WHERE target_project_id = $1 AND org_id = $2"
	if n := count(rls.WithOrg(bg, sur), from, muelle.ID, norte); n != 0 {
		t.Errorf("la organización de antes aún ve %d citas", n)
	}
	if got, want := count(rls.WithOrg(bg, este), from, muelle.ID, norte), truth(from, muelle.ID, norte); got != want || got == 0 {
		t.Errorf("la organización nueva ve %d citas de %d", got, want)
	}
}
