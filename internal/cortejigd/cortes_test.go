package cortejigd_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"jighub/internal/cortejigd"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
)

// falla rechaza el corte de «mala» y apunta a quién se le pidió.
type falla struct{ subs []string }

func (f *falla) Call(ctx context.Context, _ string, args map[string]any, _ any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sub, _ := args["sub"].(string)
	if sub == "mala" {
		return errors.New("no")
	}
	f.subs = append(f.subs, sub)
	return nil
}

func TestUnCorteFallidoNoDetieneLosDemas(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	j := &falla{}
	c := &cortejigd.Cortes{DB: pool, JigD: j}
	cancelada, cancelar := context.WithCancel(ctx)
	cancelar()
	if !c.Puede(cancelada) {
		t.Fatal("cancelar la petición se recordó como que jigd no corta")
	}
	for _, sub := range []string{"mala", "ana", "beto"} {
		if err := cortejigd.Encolar(ctx, pool, sub); err != nil {
			t.Fatal(err)
		}
	}
	j.subs = nil
	if err := c.Pasar(ctx); err == nil {
		t.Fatal("el corte fallido no se dijo")
	}
	for _, sub := range []string{"ana", "beto"} {
		if !slices.Contains(j.subs, sub) {
			t.Errorf("no se cortó a %s: %v", sub, j.subs)
		}
	}
	var pendientes []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(sub) FROM jigd_cortes WHERE hecho IS NULL`).Scan(&pendientes); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pendientes, []string{"mala"}) {
		t.Errorf("pendientes: %v", pendientes)
	}
}

// sinSonda contesta siempre con el mismo fallo.
type sinSonda struct{ err error }

func (f sinSonda) Call(context.Context, string, map[string]any, any) error { return f.err }

// Arrancar jighub antes que jigd no es tener un jigd viejo: solo entonces se pide actualizarlo.
func TestSoloSePideActualizarJigdSiNoConoceLaOrden(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	if err := cortejigd.Encolar(ctx, pool, "ana"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		err  error
		dice string
	}{
		{fmt.Errorf("%w: connection refused", jigd.ErrUnavailable), "todavía no contesta"},
		{&jigd.Error{Op: "token_revoke", Code: jigd.CodeOutdated}, "actualízalo"},
		{&jigd.Error{Op: "token_revoke", Code: "Forbidden"}, "no aceptó"},
	} {
		err := (&cortejigd.Cortes{DB: pool, JigD: sinSonda{c.err}}).Pasar(ctx)
		if err == nil || !strings.Contains(err.Error(), c.dice) || strings.Contains(err.Error(), "actualízalo") != (c.dice == "actualízalo") {
			t.Errorf("%v: %v", c.err, err)
		}
	}
}
