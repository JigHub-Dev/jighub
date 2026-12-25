package candado

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Los cerrojos fijos (líder, «en marcha», migrar y las pasadas periódicas) son del proceso entero y comparten una conexión
// por pool: con una cada uno, dos versiones a la vez no cabían en un PostgreSQL de 40. Se cierra cuando no queda ninguno.
//
// PostgreSQL deja que una misma sesión repita un cerrojo que ya tiene, así que la exclusión dentro del proceso se lleva aquí.

// marcaFijos es el application_name de esa conexión. jighub-servidor.sh la busca en el binario para contar conexiones.
const marcaFijos = "jighub-cerrojos"

const plazoFijo = 5 * time.Second

type fijos struct {
	mu      sync.Mutex
	conn    *pgx.Conn
	tenidos map[string]tenido
	muerta  chan struct{} // se cierra al perder conn

	escuchan bool // la conexión se queda abierta aunque no sostenga ningún cerrojo
	oido
}

type tenido struct {
	n          int
	compartido bool
}

var compartidas sync.Map // *pgxpool.Pool → *fijos

func fijosDe(pool *pgxpool.Pool) *fijos {
	v, _ := compartidas.LoadOrStore(pool, &fijos{})
	return v.(*fijos)
}

// cerrarSiSobra cierra la conexión si no sostiene ningún cerrojo. Con f.mu tomado.
func (f *fijos) cerrarSiSobra(ctx context.Context) {
	if f.conn != nil && (len(f.tenidos) == 0 && !f.escuchan || f.conn.IsClosed()) {
		f.tirar(ctx)
	}
}

// tirar cierra la conexión: PostgreSQL suelta todo lo que tenía. Con f.mu tomado.
func (f *fijos) tirar(ctx context.Context) {
	if f.conn != nil {
		cerrar(ctx, f.conn)
		close(f.muerta)
	}
	f.conn, f.tenidos, f.muerta = nil, nil, nil
}

// abrir deja una conexión sana. Con f.mu tomado.
func (f *fijos) abrir(ctx context.Context, pool *pgxpool.Pool) error {
	if f.conn != nil && f.conn.IsClosed() {
		f.tirar(ctx)
	}
	if f.conn != nil {
		return nil
	}
	conn, err := propia(ctx, pool, marcaFijos)
	if err != nil {
		return err
	}
	f.conn, f.tenidos, f.muerta = conn, map[string]tenido{}, make(chan struct{})
	return nil
}

func (f *fijos) intentar(ctx context.Context, pool *pgxpool.Pool, compartido bool, nombre string) (*Cerrojo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.entrar()
	defer f.mu.Unlock()
	if f.conn != nil && f.conn.IsClosed() {
		f.tirar(ctx)
	}
	t := f.tenidos[nombre]
	if t.n > 0 && !(compartido && t.compartido) {
		return nil, nil
	}
	if err := f.abrir(ctx, pool); err != nil {
		return nil, err
	}
	funcion := "pg_try_advisory_lock"
	if compartido {
		funcion += "_shared"
	}
	// Sin la cancelación de quien pide: cortar una consulta a medias cierra la conexión y suelta los cerrojos de los demás.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), plazoFijo)
	defer cancel()
	var mio bool
	err := f.conn.QueryRow(c, fmt.Sprintf("SELECT %s(%s)", funcion, clave), nombre).Scan(&mio)
	if err != nil || !mio {
		f.cerrarSiSobra(ctx)
		return nil, err
	}
	f.tenidos[nombre] = tenido{n: t.n + 1, compartido: compartido}
	return &Cerrojo{conn: f.conn, fijos: f, nombre: nombre, hueco: func() {}, muerta: f.muerta}, nil
}

func (f *fijos) vivo(ctx context.Context, conn *pgx.Conn) bool {
	f.entrar()
	defer f.mu.Unlock()
	if conn == nil || f.conn != conn || conn.IsClosed() {
		return false
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), plazoFijo)
	defer cancel()
	if conn.Ping(c) != nil {
		f.tirar(ctx)
		return false
	}
	return true
}

func (f *fijos) soltar(ctx context.Context, cerrojo *Cerrojo) {
	f.entrar()
	defer f.mu.Unlock()
	conn := cerrojo.conn
	cerrojo.conn = nil // soltar dos veces no suelta el de otro
	if conn == nil || f.conn != conn {
		return
	}
	t := f.tenidos[cerrojo.nombre]
	funcion := "pg_advisory_unlock"
	if t.compartido {
		funcion += "_shared"
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), plazoFijo)
	defer cancel()
	if _, err := conn.Exec(c, fmt.Sprintf("SELECT %s(%s)", funcion, clave), cerrojo.nombre); err != nil {
		f.tirar(ctx)
		return
	}
	if t.n--; t.n > 0 {
		f.tenidos[cerrojo.nombre] = t
	} else {
		delete(f.tenidos, cerrojo.nombre)
	}
	f.cerrarSiSobra(ctx)
}
