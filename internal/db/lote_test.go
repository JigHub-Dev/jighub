package db_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

type unaFila struct {
	id    uuid.UUID
	ids   []uuid.UUID
	at    time.Time
	nulo  *string
	lista []string
	n     int
}

func leerFila(ctx context.Context, j db.Joined, id uuid.UUID, v *unaFila) error {
	return j.QueryRow(ctx, "SELECT $1::uuid, ARRAY[$1::uuid, $1::uuid], '2026-01-02 03:04:05+00'::timestamptz, NULL::text, ARRAY['a','b'], 7", id).
		Scan(&v.id, &v.ids, &v.at, &v.nulo, &v.lista, &v.n)
}

// Lo mismo que yendo una a una, en tantas idas como consultas seguidas tenga la que más, y el fallo de una no toca a las demás.
func TestJuntasUnaIda(t *testing.T) {
	ctx := context.Background()
	pool, pedido := dbtest.Contado(t, dbtest.Pool(t))
	j := db.Joined{Pool: pool}
	id := uuid.New()
	var sola unaFila
	if err := leerFila(ctx, j, id, &sola); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE TABLE lote_prueba (n int)"); err != nil {
		t.Fatal(err)
	}
	var junta unaFila
	var numeros []int
	var segunda string
	leer := func() error {
		numeros = nil
		return db.Juntas(ctx,
			func(ctx context.Context) error { return leerFila(ctx, j, id, &junta) },
			func(ctx context.Context) error {
				rows, err := j.Query(ctx, "SELECT g FROM generate_series(1, $1::int) g", 3)
				if err != nil {
					return err
				}
				got, err := pgx.CollectRows(rows, pgx.RowTo[int])
				numeros = got
				return err
			},
			func(ctx context.Context) error {
				var a string
				if err := j.QueryRow(ctx, "SELECT 'x'::text").Scan(&a); err != nil {
					return err
				}
				return j.QueryRow(ctx, "SELECT $1::text || 'y'", a).Scan(&segunda)
			},
		)
	}
	// La primera vez pgx aún no conoce las sentencias de la conexión.
	if err := leer(); err != nil {
		t.Fatal(err)
	}
	pedido.Tomar("")
	if err := leer(); err != nil {
		t.Fatal(err)
	}
	if idas, n := pedido.Idas(), len(pedido.Tomar("")); idas != 2 || n != 4 {
		t.Errorf("%d idas y %d consultas; quería 2 y 4", idas, n)
	}
	if !reflect.DeepEqual(junta, sola) {
		t.Errorf("en lote %+v, sola %+v", junta, sola)
	}
	if !reflect.DeepEqual(numeros, []int{1, 2, 3}) || segunda != "xy" {
		t.Errorf("%v %q", numeros, segunda)
	}

	// Las de dentro viajan con las de fuera, y la misma pregunta se hace una vez.
	var a, b, c int
	uno := func(dest *int) func(context.Context) error {
		return func(ctx context.Context) error { return j.QueryRow(ctx, "SELECT $1::int", 1).Scan(dest) }
	}
	pedido.Tomar("")
	if err := db.Juntas(ctx, uno(&a), func(ctx context.Context) error { return db.Juntas(ctx, uno(&b), uno(&c)) }); err != nil {
		t.Fatal(err)
	}
	if idas, n := pedido.Idas(), len(pedido.Tomar("")); idas != 1 || n != 1 || a != 1 || b != 1 || c != 1 {
		t.Errorf("anidadas: %d idas, %d consultas, %d %d %d", idas, n, a, b, c)
	}

	// Cada una recibe su respuesta aunque otra falle, y lo que escribe no espera al lote.
	var antes, despues int
	var sinFila, rota error
	err := db.Juntas(ctx,
		func(ctx context.Context) error { return j.QueryRow(ctx, "SELECT 1").Scan(&antes) },
		func(ctx context.Context) error {
			sinFila = j.QueryRow(ctx, "SELECT n FROM lote_prueba WHERE n = 99").Scan(new(int))
			return nil
		},
		func(ctx context.Context) error {
			rota = j.QueryRow(ctx, "SELECT 1/$1::int", 0).Scan(new(int))
			return rota
		},
		func(ctx context.Context) error {
			if _, err := j.Exec(ctx, "INSERT INTO lote_prueba VALUES (1)"); err != nil {
				return err
			}
			return j.QueryRow(ctx, "SELECT 2").Scan(&despues)
		},
	)
	if antes != 1 || despues != 2 || !errors.Is(sinFila, pgx.ErrNoRows) || rota == nil || !errors.Is(err, rota) {
		t.Errorf("antes=%d despues=%d sinFila=%v rota=%v err=%v", antes, despues, sinFila, rota, err)
	}
	var filas int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM lote_prueba").Scan(&filas); err != nil || filas != 1 {
		t.Errorf("la escritura: %d %v", filas, err)
	}
}

// En una transacción van por ella (ven lo suyo sin confirmar) y lo recordado en la petición no se vuelve a preguntar.
func TestJuntasTransaccionYRecuerdo(t *testing.T) {
	base := context.Background()
	pool, pedido := dbtest.Contado(t, dbtest.Pool(t))
	j := db.Joined{Pool: pool}
	if _, err := pool.Exec(base, "CREATE TABLE lote_prueba (n int)"); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(base)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(base) }()
	ctx, fin := db.WithTx(base, tx)
	defer fin()
	if _, err := j.Exec(ctx, "INSERT INTO lote_prueba VALUES (5)"); err != nil {
		t.Fatal(err)
	}
	var a, b int
	if err := db.Juntas(ctx,
		func(ctx context.Context) error { return j.QueryRow(ctx, "SELECT n FROM lote_prueba").Scan(&a) },
		func(ctx context.Context) error {
			return j.QueryRow(ctx, "SELECT sum(n)::int FROM lote_prueba").Scan(&b)
		},
	); err != nil || a != 5 || b != 5 {
		t.Errorf("en transacción: %d %d %v", a, b, err)
	}
	fin()

	ctx = db.Remember(base)
	ask := func(ctx context.Context) (int, error) {
		return db.Once(ctx, "uno", 1, func() (v int, err error) {
			err = j.QueryRow(ctx, "SELECT 1").Scan(&v)
			return v, err
		})
	}
	dos := func() error {
		return db.Juntas(ctx,
			func(ctx context.Context) (err error) { a, err = ask(ctx); return },
			func(ctx context.Context) error { return j.QueryRow(ctx, "SELECT 2").Scan(&b) },
		)
	}
	if err := dos(); err != nil {
		t.Fatal(err)
	}
	pedido.Tomar("")
	if err := dos(); err != nil || a != 1 || b != 2 {
		t.Fatal(a, b, err)
	}
	if n := pedido.Tomar("SELECT 1"); len(n) != 0 {
		t.Errorf("volvió a preguntar lo recordado: %v", n)
	}
}

// Cada consulta se hace viendo las organizaciones de su contexto, aunque vaya con otras que ven otras.
func TestJuntasSeguridadPorFilas(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	var orgs [2]uuid.UUID
	for i, slug := range []string{"una", "otra"} {
		if err := admin.QueryRow(ctx, "INSERT INTO organizations (slug, name) VALUES ($1, $1) RETURNING id", slug).Scan(&orgs[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := admin.Exec(ctx, "INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, $2, $2, $2)", orgs[i], "de-"+slug); err != nil {
			t.Fatal(err)
		}
	}
	j := db.Joined{Pool: dbtest.CloudPool(t, admin)}
	var vistos [4][]string
	mirar := func(i int, con func(context.Context) context.Context) func(context.Context) error {
		return func(ctx context.Context) error {
			rows, err := j.Query(con(ctx), "SELECT slug FROM projects ORDER BY slug")
			if err != nil {
				return err
			}
			vistos[i], err = pgx.CollectRows(rows, pgx.RowTo[string])
			return err
		}
	}
	deOrg := func(id uuid.UUID) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context { return rls.WithOrg(ctx, id) }
	}
	nada := func(ctx context.Context) context.Context { return ctx }
	if err := db.Juntas(ctx, mirar(0, deOrg(orgs[0])), mirar(1, deOrg(orgs[1])), mirar(2, nada), mirar(3, deOrg(orgs[0]))); err != nil {
		t.Fatal(err)
	}
	want := [4][]string{{"de-una"}, {"de-otra"}, nil, {"de-una"}}
	for i := range want {
		if len(vistos[i]) != len(want[i]) || (len(want[i]) == 1 && vistos[i][0] != want[i][0]) {
			t.Errorf("lectura %d vio %v; quería %v", i, vistos[i], want[i])
		}
	}
}
