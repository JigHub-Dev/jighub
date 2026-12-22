package accounts_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// El tope de altas del día no se salta a la vez, desactivando ni sacando al agente de la organización; es de cada persona, la
// administración no lo tiene y vuelve a haber sitio pasadas las 24 horas.
func TestTopeDeAltasDeAgentesPorDia(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.AgentsPerDay = 2
	ana := e.caller(e.outsider)
	create := func(c accounts.Caller, in accounts.AgentInput) (store.User, error) {
		return e.svc.CreateAgent(ctx, c, in)
	}
	refused := func(err error, what string) {
		t.Helper()
		var ae *accounts.Error
		if !errors.As(err, &ae) || ae.Kind != accounts.KindRate || ae.Retry <= 0 {
			t.Errorf("%s: error %v, se esperaba el tope del día con su espera", what, err)
		}
	}

	errs := make(chan error, 6)
	for i := range cap(errs) {
		go func() {
			_, err := create(ana, accounts.AgentInput{Handle: fmt.Sprintf("bot-%d", i)})
			errs <- err
		}()
	}
	created := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			created++
		} else {
			refused(err, "alta a la vez")
		}
	}
	if created != 2 {
		t.Fatalf("se crearon %d agentes con un tope de 2 al día", created)
	}
	agents, err := e.q.ListAgentsOfUser(ctx, &e.outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetAgentDisabled(ctx, ana, agents[0], true); err != nil {
		t.Fatal(err)
	}
	_, err = create(ana, accounts.AgentInput{Handle: "relevo"})
	refused(err, "crear después de desactivar")

	// Los de una organización cuentan contra quien los crea, también después de sacarlos de ella.
	maint := e.caller(e.maint)
	for i := range 2 {
		bot, err := create(maint, accounts.AgentInput{Handle: fmt.Sprintf("casa-%d", i), Org: &e.org})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, bot.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, err = create(maint, accounts.AgentInput{Handle: "casa-2", Org: &e.org})
	refused(err, "crear en la organización después de sacar")
	_, err = create(maint, accounts.AgentInput{Handle: "de-mante"})
	refused(err, "crear uno propio con el cupo gastado en la organización")

	for i := range 3 {
		if _, err := create(e.caller(e.admin), accounts.AgentInput{Handle: fmt.Sprintf("adm-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := e.pool.Exec(ctx, "UPDATE users SET created_at = now() - interval '25 hours' WHERE created_by = $1", e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := create(ana, accounts.AgentInput{Handle: "relevo"}); err != nil {
		t.Fatalf("pasadas las 24 horas: %v", err)
	}
}
