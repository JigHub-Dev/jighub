package candado

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// La conexión de los cerrojos fijos pasa el día quieta: Escuchar espera en ella los avisos de la base (LISTEN), sin gastar
// otra. Quien necesita un cerrojo interrumpe la espera, y se vuelve a ella al soltar la conexión.

// oido es lo que necesitan los fijos para interrumpir la espera.
type oido struct {
	quieren atomic.Int32 // cuántos esperan la conexión
	mu      sync.Mutex
	cortar  context.CancelFunc // la espera en curso; nil si no hay
}

func (o *oido) poner(cortar context.CancelFunc) {
	o.mu.Lock()
	o.cortar = cortar
	o.mu.Unlock()
}

// entrar toma la conexión, interrumpiendo a quien escucha.
func (f *fijos) entrar() {
	f.quieren.Add(1)
	f.oido.mu.Lock()
	if f.cortar != nil {
		f.cortar()
	}
	f.oido.mu.Unlock()
	f.mu.Lock()
	f.quieren.Add(-1)
}

// Escuchar espera los avisos de un canal hasta que ctx acabe. conectado se llama cada vez que empieza a escuchar (al arrancar y
// tras perder la conexión: lo avisado entretanto no llega) y perdido cuando deja de hacerlo; aviso, con el texto de cada uno.
// Ninguno puede tardar ni pedir cerrojos.
func Escuchar(ctx context.Context, pool *pgxpool.Pool, canal string, conectado, perdido func(), aviso func(string)) {
	f := fijosDe(pool)
	var oyendo *pgx.Conn // la conexión en la que ya se pidió el canal
	defer func() {
		f.entrar()
		defer f.mu.Unlock()
		f.escuchan = false
		f.cerrarSiSobra(ctx)
	}()
	for ctx.Err() == nil {
		n, conn, err := f.esperar(ctx, pool, canal, oyendo, conectado)
		if n != nil {
			aviso(n.Payload)
		}
		if conn != oyendo && oyendo != nil {
			perdido()
		}
		oyendo = conn
		if err != nil && conn == nil {
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
		for f.quieren.Load() > 0 { // pasan antes los que piden un cerrojo
			time.Sleep(time.Millisecond)
		}
	}
}

// esperar es una espera: hasta un aviso, hasta que alguien pida la conexión o hasta que se pierda. Devuelve la conexión en la
// que quedó escuchando; nil si se perdió.
func (f *fijos) esperar(ctx context.Context, pool *pgxpool.Pool, canal string, oyendo *pgx.Conn, conectado func()) (*pgconn.Notification, *pgx.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.escuchan = true
	if err := f.abrir(ctx, pool); err != nil {
		return nil, nil, err
	}
	if f.conn != oyendo {
		c, cancel := context.WithTimeout(ctx, plazoFijo)
		_, err := f.conn.Exec(c, "LISTEN "+pgx.Identifier{canal}.Sanitize())
		cancel()
		if err != nil {
			f.tirar(ctx)
			return nil, nil, err
		}
		conectado()
	}
	w, cancel := context.WithCancel(ctx)
	defer cancel()
	f.poner(cancel)
	defer f.poner(nil)
	if f.quieren.Load() > 0 {
		return nil, f.conn, nil
	}
	n, err := f.conn.WaitForNotification(w)
	if err != nil && w.Err() == nil || f.conn.IsClosed() { // no la interrumpió nadie: se perdió
		f.tirar(ctx)
		return nil, nil, err
	}
	return n, f.conn, nil
}

// oyen dice si alguien escucha en la conexión.
func (f *fijos) oyen() bool {
	f.entrar()
	defer f.mu.Unlock()
	return f.escuchan
}
