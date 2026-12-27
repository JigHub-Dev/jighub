package issues_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// tandaEnv es un proyecto con seguridad por filas, como en la nube.
type tandaEnv struct {
	admin *pgxpool.Pool // ve todo
	svc   *issues.Service
	q     *store.Queries
	cp    conv.Project
	ctx   context.Context // en la organización del proyecto
}

func tandaSetup(t *testing.T) tandaEnv {
	t.Helper()
	admin := dbtest.Pool(t)
	ctx := context.Background()
	aq := store.New(admin)
	org, err := aq.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := aq.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := aq.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	// Alguien que sigue el proyecto: a quien no se debe avisar de lo importado.
	if _, err := admin.Exec(ctx, "INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $2, 'todo', true)", ana.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "INSERT INTO labels (org_id, project_id, name, color) VALUES ($1, $2, 'Bug', 'd73a4a')", org.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	cloud := dbtest.CloudPool(t, admin)
	q := store.New(cloud)
	c := conv.New(cloud, q)
	c.Meter = &accounts.TextLimit{}
	return tandaEnv{admin: admin, svc: issues.New(cloud, q, c, labels.New(q, c)), q: q, ctx: rls.WithOrg(ctx, org.ID),
		cp: conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}}
}

// tandaInputs tiene de todo lo que un issue de origen puede traer.
func tandaInputs() []issues.ImportInput {
	at := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	closed := at.Add(50 * time.Hour)
	estimate, huge := int32(5), int32(5000)
	ms := &issues.ImportMilestone{Title: "v1.0", Description: "Primera", Closed: true, Due: &closed,
		CreatedAt: at.Add(-time.Hour), ClosedAt: &closed}
	base := func(n int) issues.ImportInput {
		return issues.ImportInput{Source: "github.com/acme/app", SourceNumber: n, SourceUpdated: at.Add(time.Duration(n) * time.Hour),
			Title: fmt.Sprintf("Issue %d", n), Body: fmt.Sprintf("Texto %d, ver `#1` y \\#2", n), Author: "github:octo", Open: true,
			CreatedAt: at, By: "ana"}
	}
	a := base(1)
	a.Labels = []issues.ImportLabel{{Name: "bug", Color: "000000"}, {Name: "nueva", Color: "#0E8A16", Description: "d"}, {Name: "BUG"}}
	a.Milestone, a.Type, a.Assignees, a.Pending = ms, "Bug", []string{"ana", "nadie"}, true
	a.Column = "doing"
	a.Comments = []issues.ImportComment{
		{SourceID: 101, Author: "github:x", Body: "uno jh_pat_" + strings.Repeat("a", 40), CreatedAt: at.Add(90 * time.Hour)},
		{SourceID: 102, Author: "github:y", Body: "  ", CreatedAt: at.Add(95 * time.Hour)},
		{SourceID: 103, Author: "github:y", Body: "dos", CreatedAt: at.Add(2 * time.Hour)},
		{SourceID: 103, Author: "github:y", Body: "dos otra vez", CreatedAt: at.Add(3 * time.Hour)},
	}
	b := base(2)
	b.Open, b.Reason, b.ClosedBy, b.ClosedAt = false, issues.NotPlanned, "github:maint", &closed
	b.Locked, b.LockReason, b.Kind, b.Due, b.Estimate = true, "ruido", "pregunta", "2024-07-01", &estimate
	b.Milestone, b.Type, b.Column = ms, "Raro", "review"
	b.Comments = []issues.ImportComment{{SourceID: 201, Author: "github:x", Body: "cerrado", CreatedAt: closed}}
	sinTitulo := base(3)
	sinTitulo.Title = "  "
	c := base(4)
	c.Open, c.Body, c.SourceUpdated = false, "", time.Time{}
	c.Locked, c.LockReason, c.Due, c.Estimate = true, "inventado", "mañana", &huge
	d := base(5)
	d.Title, d.Author = strings.Repeat("largo ", 60), ""
	d.Assignees = []string{"ANA"}
	return []issues.ImportInput{a, b, sinTitulo, c, d}
}

var (
	tandaUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	tandaHora = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(\+\d\d:\d\d|Z)?`)
)

// dump es toda la base sin ids ni horas de ahora: cada uuid se cambia por la huella de la fila que identifica.
func dump(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, "SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY 1")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ table, id, text string }
	var all []row
	thisYear := strconv.Itoa(time.Now().Year())
	for _, table := range tables {
		r, err := pool.Query(ctx, "SELECT to_jsonb(x)::text FROM "+pgx.Identifier{table}.Sanitize()+" x")
		if err != nil {
			t.Fatal(err)
		}
		list, err := pgx.CollectRows(r, pgx.RowTo[string])
		if err != nil {
			t.Fatal(table, err)
		}
		for _, s := range list {
			var m map[string]any
			dec := json.NewDecoder(strings.NewReader(s))
			dec.UseNumber()
			if err := dec.Decode(&m); err != nil {
				t.Fatal(err)
			}
			delete(m, "sso_ref") // al azar
			id, _ := m["id"].(string)
			if _, serial := m["id"].(json.Number); serial {
				m["id"] = "serie"
			}
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			text := tandaHora.ReplaceAllStringFunc(string(b), func(v string) string {
				if strings.HasPrefix(v, thisYear) {
					return "AHORA"
				}
				return v
			})
			all = append(all, row{table, id, text})
		}
	}
	label := map[string]string{}
	plain := func(s string) string {
		return tandaUUID.ReplaceAllStringFunc(s, func(u string) string {
			if l, ok := label[u]; ok {
				return l
			}
			return "U"
		})
	}
	for range 4 {
		next := map[string]string{}
		for _, r := range all {
			if tandaUUID.MatchString(r.id) {
				h := sha256.Sum256([]byte(r.table + plain(r.text)))
				next[r.id] = fmt.Sprintf("%s:%x", r.table, h[:5])
			}
		}
		label = next
	}
	out := make([]string, len(all))
	for i, r := range all {
		out[i] = r.table + " " + plain(r.text)
	}
	slices.Sort(out)
	return out
}

// Por tandas queda la base igual que de uno en uno, y no se avisa a nadie.
func TestImportBatchLeavesTheSameAsOneByOne(t *testing.T) {
	one, batch := tandaSetup(t), tandaSetup(t)

	var want []issues.ImportResult
	var wantErr []bool
	for _, in := range tandaInputs() {
		res, err := one.svc.Import(one.ctx, one.cp, in)
		want, wantErr = append(want, res), append(wantErr, err != nil)
	}
	got, errs, err := batch.svc.ImportNewBatch(batch.ctx, batch.cp, tandaInputs())
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if (errs[i] != nil) != wantErr[i] {
			t.Fatalf("issue %d: error %v, uno a uno %v", i, errs[i], wantErr[i])
		}
		w := want[i]
		// El comentario repetido cuenta en los dos; lo demás del resultado es igual.
		if !wantErr[i] && got[i] != w {
			t.Fatalf("issue %d: %+v, uno a uno %+v", i, got[i], w)
		}
	}

	a, b := dump(t, one.admin), dump(t, batch.admin)
	var only []string
	for _, l := range a {
		if !slices.Contains(b, l) {
			only = append(only, "uno a uno: "+l)
		}
	}
	for _, l := range b {
		if !slices.Contains(a, l) {
			only = append(only, "tanda:     "+l)
		}
	}
	if len(only) > 0 || len(a) != len(b) {
		t.Fatalf("la base difiere (%d y %d filas):\n%s", len(a), len(b), strings.Join(only, "\n"))
	}

	count := func(sql string) (n int) {
		if err := batch.admin.QueryRow(context.Background(), sql).Scan(&n); err != nil {
			t.Fatal(sql, err)
		}
		return n
	}
	for _, sql := range []string{
		"SELECT count(*) FROM notifications", "SELECT count(*) FROM conv_notices", "SELECT count(*) FROM notice_sends",
		"SELECT count(*) FROM webhook_deliveries", "SELECT count(*) FROM conv_comments WHERE follow_after IS NOT NULL",
	} {
		if n := count(sql); n != 0 {
			t.Fatalf("lo importado no avisa: %s = %d", sql, n)
		}
	}
	// Bloquear o estimar no cambian la fecha que traía el issue: queda la más reciente entre ella y sus comentarios.
	closed := time.Date(2024, 3, 3, 12, 0, 0, 0, time.UTC)
	for title, want := range map[string]time.Time{"Issue 2": closed, "Issue 4": time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)} {
		for _, e := range []tandaEnv{one, batch} {
			var got time.Time
			if err := e.admin.QueryRow(context.Background(), "SELECT updated_at FROM issues WHERE title = $1", title).Scan(&got); err != nil || !got.Equal(want) {
				t.Fatalf("%s: actualizado %v (%v), quería %v", title, got.UTC(), err, want)
			}
		}
	}
	// El hito lleva las fechas del origen, no las de la importación.
	for _, e := range []tandaEnv{one, batch} {
		var made, done time.Time
		err := e.admin.QueryRow(context.Background(), "SELECT created_at, closed_at FROM milestones WHERE title = 'v1.0'").Scan(&made, &done)
		if err != nil || !made.Equal(closed.Add(-51*time.Hour)) || !done.Equal(closed) {
			t.Fatalf("hito creado %v y cerrado %v (%v)", made.UTC(), done.UTC(), err)
		}
	}
	// Que la comparación no sea de dos bases vacías.
	for sql, n := range map[string]int{
		"SELECT count(*) FROM issues": 4, "SELECT count(*) FROM conv_comments WHERE role = 'comment'": 4, "SELECT count(*) FROM issue_import_comments": 3,
		"SELECT count(*) FROM issue_assignees": 2, "SELECT count(*) FROM label_applications": 2, "SELECT count(*) FROM conv_events": 2,
		"SELECT count(*) FROM token_sightings": 1, "SELECT last_number FROM project_numbers": 4,
		"SELECT count(*) FROM issues WHERE locked AND type_id IS NULL": 2, "SELECT count(*) FROM issues WHERE type_id IS NOT NULL": 1,
	} {
		if got := count(sql); got != n {
			t.Fatalf("%s = %d, quería %d", sql, got, n)
		}
	}
}

// Un texto que la base no admite deja la tanda entera sin guardar, sin gastar números; los demás entran después.
func TestImportBatchWithABadIssueSavesNothing(t *testing.T) {
	e := tandaSetup(t)
	in := tandaInputs()
	in[3].Comments = []issues.ImportComment{{SourceID: 401, Author: "github:x", Body: "con un nulo \x00", CreatedAt: in[3].CreatedAt}}
	if _, _, err := e.svc.ImportNewBatch(e.ctx, e.cp, in); err == nil {
		t.Fatal("la tanda no debía entrar")
	}
	for _, table := range []string{"issues", "conv_comments", "issue_imports", "conv_events", "project_numbers", "project_text"} {
		var n int
		if err := e.admin.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: %d filas %v", table, n, err)
		}
	}
	if res, err := e.svc.Import(e.ctx, e.cp, in[0]); err != nil || res.Number != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := e.svc.Import(e.ctx, e.cp, in[3]); err == nil {
		t.Fatal("el malo tampoco entra solo")
	}
}

// La tanda va con los permisos de quien importa: desde otra organización no escribe ni ve nada.
func TestImportBatchKeepsRowSecurity(t *testing.T) {
	e := tandaSetup(t)
	ctx := context.Background()
	other, err := store.New(e.admin).UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	outside := rls.WithOrg(ctx, other.ID)
	in := tandaInputs()
	for i := range in {
		in[i].Labels, in[i].Milestone, in[i].Type, in[i].Assignees = nil, nil, "", nil // que llegue a escribir la tanda
	}
	if _, _, err := e.svc.ImportNewBatch(outside, e.cp, in); err == nil {
		t.Fatal("otra organización no puede importar aquí")
	}
	var n int
	if err := e.admin.QueryRow(ctx, "SELECT count(*) FROM issues").Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if _, _, err := e.svc.ImportNewBatch(e.ctx, e.cp, in); err != nil {
		t.Fatal(err)
	}
	if known, err := e.svc.KnownImports(outside, e.cp, in[0].Source, []int{1, 2}); err != nil || len(known) != 0 {
		t.Fatalf("%v %v", known, err)
	}
	if here, err := e.svc.ImportedHere(e.ctx, e.cp, in[0].Source, []int{1, 2, 99}); err != nil || len(here) != 2 || here[2] != 2 {
		t.Fatalf("%v %v", here, err)
	}
}
