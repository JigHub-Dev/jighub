package approvals_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Borrar la cuenta que responde por un agente le quita el nombre al agente, pero no saca del cambio a quien lo lanzó: lo que
// sigue esperando aprobación tampoco es suyo de juzgar después. Vale por su nombre, por el de un subagente, por uno de antes de
// renombrarlo y por el vinculado.
func TestBorrarLaCuentaNoDevuelveElVotoAQuienLanzo(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-borradas", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	user := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	beto, fede, eva := user("beto"), user("fede"), user("eva")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot-viejo", DisplayName: "bot", ResponsibleUserID: &beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "robot", ID: bot.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "robot-viejo", Subject: bot.ID, RenamedBy: &beto.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"carril"}, UserID: bot.ID, CreatedBy: beto.ID}); err != nil {
		t.Fatal(err)
	}
	// fede no responde por el agente: le crea un token, y con él entra lo retenido.
	if _, err := pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, expires_at)
		VALUES ($1, 't', 'p', '\x01', '{project.land}', $2, now() + interval '1 day')`, bot.ID, fede.ID); err != nil {
		t.Fatal(err)
	}
	held := time.Now().UnixMilli()

	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	check := func(when string) {
		t.Helper()
		for _, name := range []string{"robot", "robot/sub-1", "robot-viejo", "carril"} {
			a := jigd.Approval{ID: "A1", State: "pending", Agent: name, CreatedMs: held}
			for _, c := range []struct {
				u    store.User
				want bool
			}{{fede, true}, {eva, false}} {
				st, err := rule.Standing(ctx, p, authz.ActorOf(c.u), a)
				if err != nil || st.Own != c.want {
					t.Errorf("%s, %s, %s: propio %v (%v), se esperaba %v", when, name, c.u.Handle, st.Own, err, c.want)
				}
			}
			ids, err := approvals.Launchers(ctx, q, org.ID, name, approvals.SpanOf(held, held))
			if err != nil || !slices.Contains(ids, fede.ID) {
				t.Errorf("%s: quién lanzó a %s: %v (%v)", when, name, ids, err)
			}
		}
	}
	check("antes de borrar")
	svc := accounts.New(pool, authz.New(q))
	if _, err := svc.CloseAccount(ctx, accounts.Caller{Actor: authz.ActorOf(beto)}, accounts.ClosingInput{Typed: "beto"}); err != nil {
		t.Fatal(err)
	}
	if gone, err := q.GetUser(ctx, bot.ID); err != nil || !gone.DeletedAt.Valid || gone.Handle == "robot" {
		t.Fatalf("el agente no quedó borrado: %+v (%v)", gone, err)
	}
	check("con la cuenta borrada")
}
