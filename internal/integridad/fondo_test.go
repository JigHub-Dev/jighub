package integridad

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type ajusteFijo string

func (a ajusteFijo) GetInstanceSetting(context.Context, string) (string, error) {
	if a == "" {
		return "", pgx.ErrNoRows
	}
	return string(a), nil
}

func TestFondoUnaALaVez(t *testing.T) {
	var f Fondo
	soltar, guardado := make(chan struct{}), make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	revisar := func(ctx context.Context) Informe {
		<-soltar
		return Informe{OK: true, Complete: ctx.Err() == nil}
	}
	guardar := func(_ context.Context, texto string) error { guardado <- texto; return nil }
	if !f.Lanzar(ctx, revisar, guardar) || f.Lanzar(ctx, revisar, guardar) || !f.Corriendo() {
		t.Fatal("una a la vez")
	}
	cancel() // la petición que la pidió ya se fue
	close(soltar)
	select {
	case texto := <-guardado:
		g, err := Ultimo(context.Background(), ajusteFijo(texto))
		if err != nil || g == nil || !g.Report.OK || !g.Report.Complete || g.FinishedAt.IsZero() {
			t.Fatalf("%+v %v", g, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no se guardó")
	}
	if g, err := Ultimo(context.Background(), ajusteFijo("")); g != nil || err != nil {
		t.Errorf("sin nada guardado: %+v %v", g, err)
	}
}
