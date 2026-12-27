// Package timbre despierta lo que espera un cambio en la base, para que nadie tenga que preguntar cada segundo. Los disparadores
// tocan (`jighub_tocar`, migración timbre) al confirmarse el cambio; aquí se escucha, por la conexión de los cerrojos fijos, y se
// pasa a quien espera ese tema.
//
// La cola de River tiene su propio aviso para lo que ya se puede trabajar (internal/db/timbre.go lo manda siempre), pero no
// para lo que queda «disponible» con hora futura: un reintento corto, un aplazado o un programado que vence en segundos. De eso se
// encarga el timbre, que avisa a River a su hora.
package timbre

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/backoff"
	"jighub/internal/candado"
	"jighub/internal/rls"
)

// Temas. Los escribe la migración: cambiar uno es cambiar los dos.
const (
	Cortes  = "cortes"  // hay algo que cortar en jigd (jigd_cortes)
	Cierres = "cierres" // hay un proyecto que cerrar en jig (jig_pending_closes)
	Dudas   = "dudas"   // cambió qué proyectos están en duda
	cola    = "cola"    // «cola <nombre> <ms>»: hay trabajo de esa cola para dentro de tanto
)

const (
	// paso junta los trabajos que vencen casi a la vez en un solo aviso.
	paso = 50 * time.Millisecond
	// repaso es cada cuánto se mira la cola mientras no se escucha, y durante alcance desde que se vuelve a escuchar: el aviso
	// de River llega por su conexión, que puede tardar más en volver.
	repaso = time.Second
)

var alcance = time.Minute // lo acortan las pruebas

// Timbre reparte los avisos dentro del proceso. Un *Timbre nil no avisa nunca y Vivo dice que no.
type Timbre struct {
	Pool *pgxpool.Pool

	vivo atomic.Bool

	mu     sync.Mutex
	oyen   map[string][]chan struct{}
	vencen map[vence]bool
	mirar  time.Time     // hasta cuándo se repasa la cola aunque se escuche
	nuevo  chan struct{} // cambió vencen o vivo
}

type vence struct {
	cola   string
	cuando int64 // en pasos
}

// Nuevo prepara el timbre; empieza a escuchar con Run.
func Nuevo(pool *pgxpool.Pool) *Timbre {
	return &Timbre{Pool: pool, oyen: map[string][]chan struct{}{}, vencen: map[vence]bool{}, nuevo: make(chan struct{}, 1)}
}

// Vivo dice si se está escuchando. Mientras no, quien espera un aviso tiene que preguntar como si no hubiera timbre.
func (t *Timbre) Vivo() bool { return t != nil && t.vivo.Load() }

// Oir devuelve por dónde llegan los avisos de unos temas. También llega uno al empezar o dejar de escuchar: hay que mirar de
// nuevo qué hay, y cuánto esperar.
func (t *Timbre) Oir(temas ...string) <-chan struct{} {
	if t == nil {
		return nil
	}
	c := make(chan struct{}, 1)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, tema := range temas {
		t.oyen[tema] = append(t.oyen[tema], c)
	}
	return c
}

func tocar(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default: // ya tiene uno sin recoger
	}
}

// Tocar avisa a mano de un tema: lo cambió algo que no está en la base.
func (t *Timbre) Tocar(tema string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.oyen[tema] {
		tocar(c)
	}
}

func (t *Timbre) todos(vivo bool) {
	t.vivo.Store(vivo)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.mirar = time.Now().Add(alcance)
	for _, cs := range t.oyen {
		for _, c := range cs {
			tocar(c)
		}
	}
	tocar(t.nuevo)
}

func (t *Timbre) aviso(texto string) {
	tema, resto, _ := strings.Cut(texto, " ")
	if tema != cola {
		t.Tocar(tema)
		return
	}
	nombre, ms, _ := strings.Cut(resto, " ")
	n, err := strconv.ParseInt(ms, 10, 64)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.anotar(nombre, time.Now().Add(time.Duration(n)*time.Millisecond))
	tocar(t.nuevo)
}

// anotar deja apuntado que una cola tiene trabajo a esa hora. Con t.mu tomado.
func (t *Timbre) anotar(nombre string, cuando time.Time) {
	t.vencen[vence{nombre, cuando.UnixNano()/int64(paso) + 1}] = true
}

// Run escucha hasta que ctx acabe.
func (t *Timbre) Run(ctx context.Context) {
	ctx = rls.Maintenance(ctx, "despertar la cola a la hora en que vence un trabajo") // idioma: no: motivo interno de RLS
	var esquema string                                                                // los canales de cada instalación (y de cada prueba) son los suyos
	for t.Pool.QueryRow(ctx, "SELECT current_schema()").Scan(&esquema) != nil {
		if !backoff.Sleep(ctx, repaso) {
			return
		}
	}
	listo := make(chan struct{})
	go func() {
		defer close(listo)
		t.colas(ctx, esquema)
	}()
	candado.Escuchar(ctx, t.Pool, esquema+".jighub", func() { t.todos(true) }, func() { t.todos(false) }, t.aviso)
	<-listo
}

// colas avisa a River de lo que vence, a su hora.
func (t *Timbre) colas(ctx context.Context, esquema string) {
	fallos := 0
	for ctx.Err() == nil {
		toca, siguiente, repasar := t.vencidas(time.Now())
		var err error
		if repasar {
			toca, err = t.repasar(ctx)
			siguiente = min(siguiente, repaso)
		}
		if err == nil && len(toca) > 0 {
			_, err = t.Pool.Exec(ctx, `SELECT pg_notify($1, format('{"queue": "%s"}', q)) FROM unnest($2::text[]) AS q GROUP BY q`, esquema+".river_insert", toca)
		}
		if err == nil {
			fallos = 0
		} else if ctx.Err() == nil {
			t.mu.Lock()
			for _, q := range toca {
				t.anotar(q, time.Now().Add(repaso))
			}
			t.mu.Unlock()
			siguiente = min(siguiente, repaso)
			if fallos++; fallos == 1 {
				slog.WarnContext(ctx, "cola: no se pudo avisar de los trabajos que vencen; se reintenta", "error", err)
			}
		}
		reloj := time.NewTimer(siguiente)
		select {
		case <-ctx.Done():
		case <-t.nuevo:
		case <-reloj.C:
		}
		reloj.Stop()
	}
}

// vencidas se lleva las colas a las que ya les toca y dice cuánto falta para la siguiente, y si hay que repasar la base.
func (t *Timbre) vencidas(ahora time.Time) (toca []string, siguiente time.Duration, repasar bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	siguiente = 24 * time.Hour
	for v := range t.vencen {
		if falta := time.Unix(0, v.cuando*int64(paso)).Sub(ahora); falta <= 0 {
			toca = append(toca, v.cola)
			delete(t.vencen, v)
		} else {
			siguiente = min(siguiente, falta)
		}
	}
	return toca, siguiente, !t.vivo.Load() || ahora.Before(t.mirar)
}

// repasar mira en la base qué colas tienen algo que ya se puede trabajar y apunta lo que vence después.
func (t *Timbre) repasar(ctx context.Context) (toca []string, err error) {
	rows, err := t.Pool.Query(ctx, `SELECT queue, bool_or(scheduled_at <= now()), extract(epoch FROM min(scheduled_at) FILTER (WHERE scheduled_at > now()) - now())::float8
FROM river_job WHERE state = 'available' GROUP BY queue`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	t.mu.Lock()
	defer t.mu.Unlock()
	for rows.Next() {
		var nombre string
		var ya bool
		var falta *float64
		if err := rows.Scan(&nombre, &ya, &falta); err != nil {
			return nil, err
		}
		if ya {
			toca = append(toca, nombre)
		}
		if falta != nil {
			t.anotar(nombre, time.Now().Add(time.Duration(*falta*float64(time.Second))))
		}
	}
	return toca, rows.Err()
}
