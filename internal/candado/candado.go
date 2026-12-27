// Package candado son los cerrojos asesores de PostgreSQL con los que varios procesos de jighub sobre la misma base se
// reparten lo que solo puede hacer uno (migrar, mandar correo, sondear jigd, rotar claves). Mientras se actualiza sin cortes hay
// dos versiones a la vez, así que todo lo que no sea idempotente pasa por aquí.
//
// Cada cerrojo vive en una conexión fuera del pool (los fijos comparten una, ver fijos.go): si el proceso cae, PostgreSQL lo
// suelta solo y no queda nada que limpiar. El esquema entra en la clave, así dos instalaciones en la misma base (o las pruebas, una por esquema) no se estorban.
//
// Como cada uno cuesta una conexión de las que admite PostgreSQL (y al actualizar hay dos procesos), los de trabajo tienen tope
// por proceso: un cuarto del pool, dos como poco. Para que el tope no pueda causar un abrazo mortal hay tres clases:
//   - de turno (la de siempre): quien lo tiene puede pedir además uno interior;
//   - interior (Interior): se toma con un turno en la mano; quien lo tiene no espera ningún otro cerrojo, así que siempre se
//     suelta. Tiene su propio tope, igual de grande;
//   - fija (Fijo, y siempre Compartido, ASolas y Lider): arranque, líder y pasadas periódicas, todos en la misma conexión, así
//     que no se cuentan. El líder y el anuncio de proceso en marcha no se sueltan hasta apagar: con tope, ocuparían un hueco siempre.
//
// Sin hueco no se espera dentro de la llamada: Intentar devuelve ErrLleno y Esperar lo vuelve a pedir hasta que venza ctx.
package candado

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cerrojo es un cerrojo tomado. Se suelta con Soltar (o solo, si la conexión muere).
type Cerrojo struct {
	conn   *pgx.Conn
	hueco  func() // devuelve el sitio bajo el tope, una sola vez
	fijos  *fijos // los fijos: la conexión compartida y el nombre con que se tomó
	nombre string
	muerta <-chan struct{} // los fijos: se cierra si se pierde la conexión
}

// ErrLleno dice que el proceso ya tiene todos los cerrojos de esa clase que puede tener a la vez.
var ErrLleno = errors.New("candado: demasiados cerrojos a la vez en este proceso") // idioma: no

type clase int

const (
	turno clase = iota
	interior
	fijo
)

type claseKey struct{}

// Interior marca los cerrojos que se piden con ctx como interiores: se toman teniendo otro y quien los tiene no espera ninguno.
func Interior(ctx context.Context) context.Context {
	return context.WithValue(ctx, claseKey{}, interior)
}

// Fijo marca los cerrojos que se piden con ctx como fuera de tope: solo para los que por construcción son muy pocos.
func Fijo(ctx context.Context) context.Context { return context.WithValue(ctx, claseKey{}, fijo) }

var cupos sync.Map // *pgxpool.Pool → *[2]chan struct{}, uno por clase con tope

// cupo pide sitio para un cerrojo de la clase de ctx y devuelve cómo dejarlo.
func cupo(ctx context.Context, pool *pgxpool.Pool) (func(), error) {
	c, _ := ctx.Value(claseKey{}).(clase)
	if c == fijo {
		return func() {}, nil
	}
	v, ok := cupos.Load(pool)
	if !ok {
		n := max(2, int(pool.Config().MaxConns)/4)
		v, _ = cupos.LoadOrStore(pool, &[2]chan struct{}{make(chan struct{}, n), make(chan struct{}, n)})
	}
	huecos := v.(*[2]chan struct{})[c]
	select {
	case huecos <- struct{}{}:
		return sync.OnceFunc(func() { <-huecos }), nil
	default:
		return nil, ErrLleno
	}
}

const clave = "hashtextextended($1 || ':' || current_schema(), 0)"

// Propuesta es el nombre del cerrojo de una propuesta, y VersionDePropuesta el identificador con que se nombra el que ordena
// los cambios de su versión (subir otra, unir).
func Propuesta(id uuid.UUID) string { return "jighub:propuesta:" + id.String() }

func VersionDePropuesta(id uuid.UUID) uuid.UUID { return uuid.NewSHA1(id, []byte("version")) }

// propia abre una conexión aparte, con la configuración del pool y los latidos de TCP que permiten a PostgreSQL notar en cosa de
// un minuto (y no en horas) que la máquina entera desapareció sin cerrarla. No sale del pool: arrancarla de él (Hijack) se salta
// su BeforeClose, y el gancho de organizaciones (package rls) la recordaría para siempre.
func propia(ctx context.Context, pool *pgxpool.Pool, aplicacion string) (*pgx.Conn, error) {
	cfg := pool.Config().ConnConfig // una copia
	if aplicacion != "" {
		cfg.RuntimeParams["application_name"] = aplicacion
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, "SET tcp_keepalives_idle = 30; SET tcp_keepalives_interval = 10; SET tcp_keepalives_count = 3"); err != nil {
		cerrar(ctx, conn)
		return nil, err
	}
	return conn, nil
}

func cerrar(ctx context.Context, conn *pgx.Conn) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = conn.Close(c)
}

func intentar(ctx context.Context, pool *pgxpool.Pool, compartido bool, nombre string) (*Cerrojo, error) {
	if c, _ := ctx.Value(claseKey{}).(clase); c == fijo {
		return fijosDe(pool).intentar(ctx, pool, compartido, nombre)
	}
	funcion := "pg_try_advisory_lock"
	if compartido {
		funcion += "_shared"
	}
	dejar, err := cupo(ctx, pool)
	if err != nil {
		return nil, err
	}
	conn, err := propia(ctx, pool, "")
	if err != nil {
		dejar()
		return nil, err
	}
	var mio bool
	if err := conn.QueryRow(ctx, fmt.Sprintf("SELECT %s(%s)", funcion, clave), nombre).Scan(&mio); err != nil || !mio {
		cerrar(ctx, conn)
		dejar()
		return nil, err
	}
	return &Cerrojo{conn: conn, hueco: dejar}, nil
}

// Intentar toma el cerrojo exclusivo si está libre; si lo tiene otro devuelve nil sin error, y sin sitio bajo el tope, ErrLleno.
func Intentar(ctx context.Context, pool *pgxpool.Pool, nombre string) (*Cerrojo, error) {
	return intentar(ctx, pool, false, nombre)
}

// Compartido toma el cerrojo en modo compartido (lo pueden tener muchos a la vez) si nadie lo tiene exclusivo.
func Compartido(ctx context.Context, pool *pgxpool.Pool, nombre string) (*Cerrojo, error) {
	return intentar(Fijo(ctx), pool, true, nombre)
}

// Esperar toma el cerrojo exclusivo, esperando lo que haga falta o hasta que venza ctx. Pregunta cada poco en vez de quedarse
// bloqueado dentro de PostgreSQL: una consulta bloqueada retiene una instantánea y un `CREATE INDEX CONCURRENTLY` de quien tiene
// el cerrojo la esperaría a ella (abrazo mortal).
func Esperar(ctx context.Context, pool *pgxpool.Pool, nombre string) (*Cerrojo, error) {
	pausa := 50 * time.Millisecond
	for {
		c, err := Intentar(ctx, pool, nombre)
		// Una conexión que no llegó a abrirse a tiempo (ConnectTimeout) no es un fallo del cerrojo: se sigue esperando hasta que
		// venza ctx. Tampoco lo es estar en el tope.
		if c != nil || err != nil && !errors.Is(err, ErrLleno) && (!errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil) {
			return c, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pausa):
		}
		pausa = min(pausa*2, time.Second)
	}
}

// Vivo dice si el cerrojo sigue siendo de este proceso (la conexión responde). Un reinicio de PostgreSQL lo pierde.
func (c *Cerrojo) Vivo(ctx context.Context) bool {
	if c.fijos != nil {
		return c.fijos.vivo(ctx, c.conn)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return c.conn.Ping(ctx) == nil
}

// Soltar libera el cerrojo (cierra su conexión si es suya sola). Se puede llamar sobre un nil.
func (c *Cerrojo) Soltar(ctx context.Context) {
	if c == nil {
		return
	}
	if c.fijos != nil {
		c.fijos.soltar(ctx, c)
		return
	}
	cerrar(ctx, c.conn)
	c.hueco()
}

// ASolas corre fn si nadie más tiene el cerrojo de ese nombre; si lo tiene otro, no hace nada. Es para las pasadas periódicas
// (una por nombre entre todos los procesos): no cuenta para el tope, así el correo no se queda sin salir porque haya trabajo.
func ASolas(ctx context.Context, pool *pgxpool.Pool, nombre string, fn func(context.Context) error) error {
	c, err := Intentar(Fijo(ctx), pool, nombre)
	if err != nil || c == nil {
		return err
	}
	defer c.Soltar(ctx)
	return fn(ctx)
}

// EnTurno corre fn con el cerrojo tomado, esperando a que quien lo tenga termine.
func EnTurno(ctx context.Context, pool *pgxpool.Pool, nombre string, fn func(context.Context) error) error {
	c, err := Esperar(ctx, pool, nombre)
	if err != nil {
		return err
	}
	defer c.Soltar(ctx)
	return fn(ctx)
}
