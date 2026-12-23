package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// Silenciar desde un aviso: queda silenciada la conversación, se cierran el aviso y las novedades de lo seguido, y la
// mención se queda.
func TestAPISilenciarDesdeUnAviso(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	svc := issues.New(f.pool, f.q, cs, l)
	f.a.SetIssues(api.IssueTools{Issues: svc, Conv: cs, Labels: l})
	f.a.SetTools(api.Tools{})
	ctx := context.Background()
	cp := conv.Project{ID: f.pub.ID, OrgID: f.org.ID, OrgSlug: f.org.Slug, Slug: f.pub.Slug}
	it, err := svc.Create(ctx, cp, conv.User(f.ana.ID, "ana"), issues.CreateInput{Title: "Ruidoso"})
	if err != nil {
		t.Fatal(err)
	}
	notice := func(kind string) string {
		t.Helper()
		var id string
		if err := f.pool.QueryRow(ctx, `INSERT INTO conv_notices (recipient_user_id, project_id, kind, subject_kind, subject_key, from_name)
			VALUES ($1, $2, $3, 'issue', '1', 'beto') RETURNING id::text`, f.beto.ID, f.pub.ID, kind).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second, mention := notice("follow_comment"), notice("follow_comment"), notice("mention")
	read := func(id string) (done bool) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT read_at IS NOT NULL FROM conv_notices WHERE id = $1`, id).Scan(&done); err != nil {
			t.Fatal(err)
		}
		return done
	}
	mine := f.token(t, f.beto, f.beto, authz.UserRead, authz.UserNotifications)
	if code, obj, _ := f.send("PUT", "/api/v1/user/notifications/"+first, mine, `{"mute":true,"state":"hecha"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("van por separado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", "/api/v1/user/notifications/"+first, mine, `{"mute":true}`); code != http.StatusOK || obj["muted"] != true {
		t.Fatalf("silenciar: %d %v", code, obj)
	}
	if !read(first) || !read(second) || read(mention) {
		t.Errorf("cerrados: %v %v, la mención %v", read(first), read(second), read(mention))
	}
	sub := issues.Subject(cp, it.Number)
	if st, err := cs.SubscriptionOf(ctx, sub, f.beto.ID); err != nil || st != conv.SubMuted {
		t.Fatalf("suscripción: %q %v", st, err)
	}
	if code, obj, _ := f.send("PUT", "/api/v1/user/notifications/"+first, mine, `{"mute":false}`); code != http.StatusOK || obj["muted"] != false {
		t.Fatalf("quitar el silencio: %d %v", code, obj)
	}
	if st, _ := cs.SubscriptionOf(ctx, sub, f.beto.ID); st != "" {
		t.Errorf("quedó %q", st)
	}
}
