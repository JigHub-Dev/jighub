package candado_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/candado"
	"jighub/internal/dbtest"
)

// El cerrojo no gasta conexiones del pool: con la única ocupada, se toma igual.
func TestCerrojoNoSaleDelPool(t *testing.T) {
	cfg := dbtest.Pool(t).Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	one, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	held, err := one.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	c, err := candado.Intentar(ctx, one, "aparte")
	if err != nil || c == nil {
		t.Fatalf("con el pool lleno: %v %v", c, err)
	}
	defer c.Soltar(ctx)
	if total := one.Stat().TotalConns(); total != 1 {
		t.Fatalf("el pool cuenta %d conexiones", total)
	}
}

// Los fijos de un proceso van en una sola conexión, se excluyen igual dentro y fuera de él, y al soltarlos todos se cierra.
func TestFijosCompartenConexion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	otro, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	defer otro.Close()
	fijo := candado.Fijo(ctx)
	conexiones := func() (n int) {
		if err := pool.QueryRow(ctx, "select count(*) from pg_stat_activity where application_name = 'jighub-cerrojos' and datname = current_database()").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tomar := func(p *pgxpool.Pool, nombre string) *candado.Cerrojo {
		c, err := candado.Intentar(fijo, p, nombre)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	uno, dos := tomar(pool, "uno"), tomar(pool, "dos")
	anuncio, err := candado.Compartido(ctx, pool, "en-marcha")
	if err != nil || uno == nil || dos == nil || anuncio == nil {
		t.Fatalf("no se tomaron: %v %v %v %v", uno, dos, anuncio, err)
	}
	if n := conexiones(); n != 1 {
		t.Fatalf("hay %d conexiones de cerrojos", n)
	}
	for _, c := range []*candado.Cerrojo{tomar(pool, "uno"), tomar(pool, "en-marcha"), tomar(otro, "uno"), tomar(otro, "en-marcha")} {
		if c != nil {
			t.Fatal("se tomó un cerrojo que ya estaba tomado")
		}
	}
	uno.Soltar(ctx)
	uno.Soltar(ctx)
	if uno.Vivo(ctx) {
		t.Fatal("el soltado dice que sigue vivo")
	}
	ajeno := tomar(otro, "uno")
	if ajeno == nil {
		t.Fatal("el soltado sigue tomado")
	}
	if !dos.Vivo(ctx) || tomar(otro, "dos") != nil {
		t.Fatal("soltar uno soltó otro")
	}
	ajeno.Soltar(ctx)
	dos.Soltar(ctx)
	anuncio.Soltar(ctx)
	for range 50 { // PostgreSQL tarda un momento en dar por cerrada la conexión
		if conexiones() == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("quedan %d conexiones de cerrojos", conexiones())
}

// Con el tope de turnos lleno no se toman más, pero sí los interiores y los fijos; soltar dos veces no abre un hueco de más.
func TestTopeDeCerrojos(t *testing.T) {
	cfg := dbtest.Pool(t).Config()
	cfg.MaxConns, cfg.MinConns = 1, 0 // el tope de cada clase queda en dos
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	take := func(ctx context.Context, name string) *candado.Cerrojo {
		t.Helper()
		c, err := candado.Intentar(ctx, pool, name)
		if err != nil || c == nil {
			t.Fatalf("%s: %v %v", name, c, err)
		}
		t.Cleanup(func() { c.Soltar(context.Background()) })
		return c
	}
	full := func(ctx context.Context, name string) {
		t.Helper()
		if c, err := candado.Intentar(ctx, pool, name); !errors.Is(err, candado.ErrLleno) {
			t.Fatalf("%s: se pasó del tope: %v %v", name, c, err)
		}
	}
	first := take(ctx, "uno")
	take(ctx, "dos")
	full(ctx, "tres")
	short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if _, err := candado.Esperar(short, pool, "tres"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("esperar en el tope: %v", err)
	}
	take(candado.Interior(ctx), "dentro-1")
	take(candado.Interior(ctx), "dentro-2")
	full(candado.Interior(ctx), "dentro-3")
	take(candado.Fijo(ctx), "arranque")
	waiting := make(chan error, 1)
	go func() {
		c, err := candado.Esperar(ctx, pool, "tres")
		c.Soltar(ctx)
		waiting <- err
	}()
	first.Soltar(ctx)
	if err := <-waiting; err != nil {
		t.Fatalf("al quedar sitio: %v", err)
	}
	first.Soltar(ctx)
	take(ctx, "tres")
	full(ctx, "cuatro")
}

func TestRelevo(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	viejo, nuevo := candado.NuevoLider(pool, "prueba"), candado.NuevoLider(pool, "prueba")
	viejo.Cada, nuevo.Cada = 20*time.Millisecond, 20*time.Millisecond
	vctx, apagar := context.WithCancel(ctx)
	viejo.Intentar(ctx)
	nuevo.Intentar(ctx)
	if !viejo.Es() || nuevo.Es() {
		t.Fatalf("solo el primero es líder: %v %v", viejo.Es(), nuevo.Es())
	}
	fin := make(chan struct{})
	go func() { viejo.Correr(vctx); close(fin) }()
	nctx, parar := context.WithCancel(ctx)
	defer parar()
	go nuevo.Correr(nctx)
	time.Sleep(100 * time.Millisecond)
	if nuevo.Es() {
		t.Fatal("el suplente tomó el puesto con el líder vivo")
	}
	apagar()
	<-fin
	for limite := time.Now().Add(5 * time.Second); !nuevo.Es(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(limite) {
			t.Fatal("el suplente no tomó el relevo")
		}
	}
	// ASolas no corre mientras otro tiene el cerrojo.
	c, err := candado.Intentar(ctx, pool, "otro")
	if err != nil || c == nil {
		t.Fatal(err)
	}
	corrio := false
	if err := candado.ASolas(ctx, pool, "otro", func(context.Context) error { corrio = true; return nil }); err != nil || corrio {
		t.Fatalf("corrió=%v err=%v", corrio, err)
	}
	c.Soltar(ctx)
	// Soltar cierra la conexión: PostgreSQL libera el cerrojo un instante después.
	for limite := time.Now().Add(5 * time.Second); !corrio && time.Now().Before(limite); time.Sleep(20 * time.Millisecond) {
		if err := candado.ASolas(ctx, pool, "otro", func(context.Context) error { corrio = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if !corrio {
		t.Fatal("ASolas no corrió con el cerrojo ya suelto")
	}
}
