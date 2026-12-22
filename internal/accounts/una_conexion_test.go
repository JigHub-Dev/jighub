package accounts_test

// Con un pool de una conexión, lo que se hace con una transacción abierta y consulta por su cuenta (freno de altas, permisos de un
// agente de organización) no pide otra.

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
)

func TestCuentasConUnaSolaConexion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.verificar(t, e.org, "acme.test")
	p := e.scimCorriente(t)
	bot, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "bot-casa", Org: &e.org})
	if err != nil {
		t.Fatal(err)
	}

	pc := e.pool.Config()
	pc.MaxConns, pc.MinConns = 1, 0
	one, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	q := store.New(db.Joined{Pool: one})
	az := authz.New(q)
	svc := accounts.New(one, az)
	altas, err := auth.New(one, q, "http://localhost:8080", false)
	if err != nil {
		t.Fatal(err)
	}
	altas.Signup = auth.SignupOpen
	svc.NewDirectoryAccount = altas.DirectoryAccount
	check := func(what string, err error) {
		t.Helper()
		if n := one.Stat().CanceledAcquireCount(); n > 0 {
			t.Fatalf("%s: pidió una segunda conexión (%d esperas vencidas): %v", what, n, err)
		}
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	u, err := svc.ScimCreateUser(ctx, p, accounts.ScimUserInput{UserName: ptr("nueva@acme.test")})
	check("alta por SCIM", err)
	_, err = svc.ScimUpdateUser(ctx, p, u.ID, accounts.ScimUserInput{DisplayName: ptr("Nueva Persona")})
	check("edición por SCIM", err)

	// Un agente de la organización: saber si quien emitió su token sigue pudiendo, con la transacción abierta.
	tx, err := one.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	in, end := db.WithTx(ctx, tx)
	defer end()
	ok, err := az.Usable(in, authz.ActorOf(bot).WithToken(authz.TokenScope{Issuer: &e.owner.ID}))
	check("agente de organización", err)
	if !ok {
		t.Error("su dueña sigue pudiendo administrarlo")
	}
}
