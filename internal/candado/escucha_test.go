package candado_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/candado"
	"jighub/internal/dbtest"
)

func pronto(t *testing.T, que string, ok func() bool) {
	t.Helper()
	for fin := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(fin) {
			t.Fatal(que)
		}
	}
}

// Escuchar no estorba a los cerrojos que van por la misma conexión, y al perderla se nota al momento: se vuelve a escuchar y el
// líder deja de serlo y lo recupera sin esperar a su siguiente comprobación.
func TestEscucharCompartiendoConexion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var conectado, perdido, avisos, tomas atomic.Int32
	fin := make(chan struct{})
	go func() {
		defer close(fin)
		candado.Escuchar(ctx, pool, "prueba.canal", func() { conectado.Add(1) }, func() { perdido.Add(1) }, func(string) { avisos.Add(1) })
	}()
	pronto(t, "no escucha", func() bool { return conectado.Load() == 1 })

	l := candado.NuevoLider(pool, "lider")
	l.AlTomar(func() { tomas.Add(1) })
	go l.Correr(ctx)
	pronto(t, "no hay líder mientras se escucha", l.Es)
	for range 20 {
		c, err := candado.Intentar(candado.Fijo(ctx), pool, "corto")
		if err != nil || c == nil {
			t.Fatalf("un cerrojo mientras se escucha: %v, %v", c, err)
		}
		c.Soltar(ctx)
	}
	avisar := func() {
		if _, err := pool.Exec(ctx, "SELECT pg_notify('prueba.canal', 'x')"); err != nil {
			t.Fatal(err)
		}
	}
	avisar()
	pronto(t, "el aviso no llegó tras tomar y soltar cerrojos", func() bool { return avisos.Load() == 1 })
	if conectado.Load() != 1 || perdido.Load() != 0 {
		t.Fatalf("pedir cerrojos cerró la conexión: %d, %d", conectado.Load(), perdido.Load())
	}

	if _, err := pool.Exec(ctx, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = 'jighub-cerrojos' AND datname = current_database()"); err != nil {
		t.Fatal(err)
	}
	pronto(t, "no notó que perdió la conexión", func() bool { return perdido.Load() >= 1 && conectado.Load() >= 2 })
	pronto(t, "el líder no se enteró de que perdió su cerrojo", func() bool { return tomas.Load() >= 2 && l.Es() })
	avisar()
	pronto(t, "no volvió a escuchar", func() bool { return avisos.Load() == 2 })
	cancel()
	<-fin
}
