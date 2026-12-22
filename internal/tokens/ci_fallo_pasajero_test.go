package tokens_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// sinBase es la consulta de quien decide: mientras está caída no puede leer cuentas.
type sinBase struct {
	store.Querier
	caida *atomic.Bool
}

func (s sinBase) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if s.caida.Load() {
		return store.User{}, errors.New("la base no contesta")
	}
	return s.Querier.GetUser(ctx, id)
}

// Con JIGHUB_PROJECT_CREATION=admin, un fallo al leer la cuenta cierra el canje pero no caduca para siempre una política buena.
func TestCIUnFalloPasajeroNoCaducaLaPolitica(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	if err := c.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: c.person.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	c.policy(t, nil)
	t.Cleanup(func() { authz.RestrictCode(nil) })
	caida := &atomic.Bool{}
	az := authz.New(sinBase{c.q, caida})
	c.ex = tokens.NewExchanger(c.xenv.tok, c.keys, az, c.q, issuer, []string{aud})
	c.ex.CI = c.cli
	authz.RestrictCode(c.q)

	caida.Store(true)
	if n, err := citrust.ExpireStale(ctx, c.q, az, &c.org.ID); err == nil || n != 0 {
		t.Errorf("no poder comprobarlo es un error y no caduca: %d %v", n, err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe == nil {
		t.Error("sin poder comprobarlo, el canje sigue cerrado")
	}

	caida.Store(false)
	if n, err := citrust.ExpireStale(ctx, c.q, az, &c.org.ID); err != nil || n != 0 {
		t.Errorf("con la base de vuelta sigue vigente: %d %v", n, err)
	}
	if _, oe := c.swap(c.tok(t, nil), nil); oe != nil {
		t.Errorf("la política caducó por un fallo pasajero: %v", oe)
	}
}
