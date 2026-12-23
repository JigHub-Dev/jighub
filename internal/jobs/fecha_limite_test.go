package jobs

import (
	"context"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un issue abierto con fecha límite avisa la víspera, una sola vez por fecha, a quien lo abrió si nadie lo tiene; cambiar la
// fecha vuelve a avisar, y lo lejano, lo muy atrasado y lo cerrado no avisan.
func TestAvisoDeFechaLimite(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	now := time.Now().UTC()
	day := func(n int) string { return now.AddDate(0, 0, n).Format(time.DateOnly) }
	for _, due := range []string{day(1), day(10), day(-30), day(0), ""} {
		if _, err := svc.Create(ctx, cp, conv.User(ana.ID, "ana"), issues.CreateInput{Title: "con fecha " + due, Due: due}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE issues SET state = 'closed', close_reason = 'resolved' WHERE project_id = $1 AND number = 4`, p.ID); err != nil {
		t.Fatal(err)
	}

	hub := notify.New(q, nil, nil)
	pass := func(want int, what string) {
		t.Helper()
		sent, err := DueAlerts(ctx, q, hub, now)
		if err != nil || sent != want {
			t.Fatalf("%s: %d avisos, se esperaban %d (%v)", what, sent, want, err)
		}
	}
	pass(1, "solo el de mañana")
	pass(0, "no se repite")
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM notifications WHERE user_id = $1 AND kind = 'vence'`, ana.ID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "#1 vence el "+day(1)+": con fecha "+day(1) {
		t.Errorf("título: %q", title)
	}
	if err := svc.SetDue(ctx, cp, 2, conv.User(ana.ID, "ana"), day(-1)); err != nil {
		t.Fatal(err)
	}
	pass(1, "la fecha cambió a ayer")
}
