package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Un aviso de filtro llega una vez por issue, con freno de una hora, y deja de llegar a quien pierde el acceso.
func TestAvisosDeFiltros(t *testing.T) {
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
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	beto, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	member := func() {
		t.Helper()
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "reader"}); err != nil {
			t.Fatal(err)
		}
	}
	member()
	c := conv.New(pool, q)
	svc := issues.New(pool, q, c, labels.New(q, c))
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	open := func(by uuid.UUID, name, title string) {
		t.Helper()
		if _, err := svc.Create(ctx, cp, conv.User(by, name), issues.CreateInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	open(ana.ID, "ana", "ya estaba")

	who := issues.FilterUser{ID: beto.ID, Name: "beto"}
	f, err := svc.CreateFilter(ctx, cp, who, issues.NewFilter{Name: "Abiertos", Search: "is:open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetFilterAlert(ctx, cp, who, f.ID, true); err != nil {
		t.Fatal(err)
	}

	hub := notify.New(q, nil, nil)
	now := time.Now()
	pass := func(after time.Duration, want int, what string) {
		t.Helper()
		now = now.Add(after)
		sent, err := FilterAlerts(ctx, pool, q, hub, now)
		if err != nil || sent != want {
			t.Fatalf("%s: %d avisos, se esperaban %d (%v)", what, sent, want, err)
		}
	}
	notices := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'filtro'`, beto.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	pass(6*time.Minute, 0, "lo que ya cumplía al encender el aviso")
	open(beto.ID, "beto", "lo abrió quien recibe")
	open(ana.ID, "ana", "secreto del título")
	pass(6*time.Minute, 1, "entró uno nuevo")
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM notifications WHERE user_id = $1 AND kind = 'filtro'`, beto.ID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "1 issue nuevo en el filtro «Abiertos»: #3" {
		t.Errorf("el aviso lleva el nombre y los números, sin títulos: %q", title)
	}
	pass(6*time.Minute, 0, "repetido")

	open(ana.ID, "ana", "dentro de la hora")
	pass(6*time.Minute, 0, "el freno de una hora")
	pass(time.Hour, 1, "pasada la hora, lo acumulado")

	if _, err := pool.Exec(ctx, `DELETE FROM org_members WHERE user_id = $1`, beto.ID); err != nil {
		t.Fatal(err)
	}
	open(ana.ID, "ana", "sin acceso")
	before := notices()
	pass(2*time.Hour, 0, "sin acceso no se avisa")
	if notices() != before {
		t.Error("quien perdió el acceso recibió un aviso")
	}
	member()
	pass(2*time.Hour, 0, "al volver se empieza desde entonces")
	open(ana.ID, "ana", "con acceso otra vez")
	pass(2*time.Hour, 1, "lo nuevo desde que volvió")
}
