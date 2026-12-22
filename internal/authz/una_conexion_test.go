package authz_test

// Con una transacción abierta y un pool de una conexión, lo que authz comprueba fuera de la organización que se atiende va por esa
// misma transacción: pedir otra dejaría a cada una esperando a las demás con sus filas bloqueadas.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func TestAuthzConLaTransaccionAbiertaNoPideOtraConexion(t *testing.T) {
	w := newWorld(t) // sin t.Parallel: la restricción de código es de todo el proceso
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := w.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: w.owner.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	one := dbtest.CloudPoolSize(t, w.pool, 1)
	joined := store.New(db.Joined{Pool: one})
	authz.RestrictCode(joined)
	t.Cleanup(func() { authz.RestrictCode(nil) })

	// Se atiende «otra»: la transacción no ve «acme», que es la organización del agente.
	outer := rls.WithOrg(ctx, w.oth.ID)
	tx, err := one.Begin(outer)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(outer, tx)
	defer end()
	unseen := func(when string) {
		t.Helper()
		_, err := joined.GetOrgMemberRole(in, store.GetOrgMemberRoleParams{OrgID: w.org.ID, UserID: w.maint.ID})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("%s: la transacción ve los miembros de la otra organización (%v)", when, err)
		}
	}
	unseen("antes")

	bot := func(issuer store.User) authz.Actor {
		return authz.ActorOf(w.agentOfOrg).WithToken(authz.TokenScope{Issuer: &issuer.ID})
	}
	for name, az := range map[string]*authz.Authorizer{"por el pool unido": authz.New(joined), "por la transacción": authz.New(store.New(tx))} {
		// Con plazo: si pide una segunda conexión, no le llega y vence.
		short, stop := context.WithTimeout(in, 5*time.Second)
		ok, err := az.Usable(short, bot(w.maint))
		if err != nil || !ok {
			t.Fatalf("%s, emitido por una mantenedora: %v, %v", name, ok, err)
		}
		ok, err = az.Usable(short, bot(w.contrib))
		if err != nil || ok {
			t.Fatalf("%s, emitido por quien no administra: %v, %v", name, ok, err)
		}
		stop()
		unseen(name)
	}

	short, stop := context.WithTimeout(in, 5*time.Second)
	defer stop()
	if ok, err := authz.CheckReachJigd(short, authz.ActorOf(w.owner)); err != nil || !ok {
		t.Fatalf("quién puede escribir en jig: %v, %v", ok, err)
	}
}
