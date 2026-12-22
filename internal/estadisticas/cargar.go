package estadisticas

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Topes de lo que lee una pantalla, tenga el proyecto los cambios que tenga.
const (
	TopeCambios  = 10000
	TopeCorridas = 5000
	TopeRutas    = 100000
	TopeChoques  = 2000
)

// Vigencia es cuánto vale un cálculo antes de rehacerlo.
const Vigencia = time.Minute

// Cifras son las de un proyecto en un rango, leídas de lo que jighub ya guarda.
type Cifras struct {
	Desglose
	Desde       time.Time
	PorDia      []DiaFila
	HayCorridas bool // hay corridas en verde anotadas: sin ellas no se sabe qué quedó en verde
	Miembro     bool // con personas y choques

	Recortado      bool // había más de TopeCambios cambios en el rango
	RutasCortas    bool // las carpetas tocaban más de TopeRutas archivos
	ChoquesCortado bool
}

// Cargar lee las cifras de project desde `desde`. Comprobar que quien mira puede leer el proyecto es de quien llama; sin
// `miembro` no se leen ni las personas ni los choques (lo que no ha entrado es de los miembros, como en el enjambre).
func Cargar(ctx context.Context, q store.Querier, project uuid.UUID, desde time.Time, miembro bool) (Cifras, error) {
	c := Cifras{Desde: desde, Miembro: miembro}
	filas, err := q.StatsVentana(ctx, store.StatsVentanaParams{ProjectID: project, Tope: TopeCambios})
	if err != nil {
		return c, fmt.Errorf("estadísticas: tronco: %w", err)
	}
	revertidos := map[int64]bool{}
	for _, f := range filas {
		if f.Kind == "revert" && f.OfTx != nil {
			revertidos[*f.OfTx] = true
		}
	}
	var cambios []Cambio
	var txs []int64
	porDia := map[time.Time]int{}
	recientes := 0
	for _, f := range filas {
		if f.LandedAt.Time.Before(desde) {
			continue
		}
		recientes++
		if f.Kind != "land" {
			continue
		}
		x := Cambio{Tx: f.Tx, Agente: f.Agent, En: f.LandedAt.Time, Revertido: revertidos[f.Tx]}
		if miembro && f.Human != nil {
			x.Persona = *f.Human
		}
		cambios = append(cambios, x)
		txs = append(txs, f.Tx)
		porDia[Dia00(x.En)]++
	}
	c.Recortado = len(filas) == TopeCambios && recientes == len(filas)
	for d, n := range porDia {
		c.PorDia = append(c.PorDia, DiaFila{Dia: d, Lands: n})
	}

	if len(txs) > 0 {
		if miembro {
			cuentas, err := q.StatsCuentas(ctx, store.StatsCuentasParams{ProjectID: project, Txs: txs})
			if err != nil {
				return c, fmt.Errorf("estadísticas: autores: %w", err)
			}
			de := map[int64]string{}
			for _, a := range cuentas {
				if a.Cuenta != "" {
					de[a.Tx] = "@" + a.Cuenta
				}
			}
			for i := range cambios {
				if h := de[cambios[i].Tx]; h != "" {
					cambios[i].Persona = h
				}
			}
		}
		rutas, err := q.StatsRutas(ctx, store.StatsRutasParams{ProjectID: project, DesdeTx: slices.Min(txs), Tope: TopeRutas})
		if err != nil {
			return c, fmt.Errorf("estadísticas: rutas: %w", err)
		}
		leidas := 0
		por := map[int64][]string{}
		for _, r := range rutas {
			leidas += int(r.Archivos)
			por[r.Tx] = append(por[r.Tx], r.Ruta)
		}
		c.RutasCortas = leidas >= TopeRutas
		for i := range cambios {
			cambios[i].Rutas = por[cambios[i].Tx]
		}
	}

	// Las corridas: las que pudieron probar algo del rango.
	rows, err := q.StatsCorridasVerdes(ctx, store.StatsCorridasVerdesParams{ProjectID: project, DesdeMs: desde.UnixMilli(), Tope: TopeCorridas})
	if err != nil {
		return c, fmt.Errorf("estadísticas: corridas: %w", err)
	}
	verdes := make([]Verificada, len(rows))
	for i, r := range rows {
		verdes[i] = Verificada{Fin: time.UnixMilli(r.RunMs + r.DurationMs), Tip: r.Tip}
	}
	c.HayCorridas = len(verdes) > 0
	var medirDesde time.Time
	if len(rows) == TopeCorridas {
		medirDesde = time.UnixMilli(rows[len(rows)-1].RunMs)
	} else if ms, err := q.StatsPrimeraCorrida(ctx, project); err == nil {
		medirDesde = time.UnixMilli(ms)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return c, fmt.Errorf("estadísticas: primera corrida: %w", err)
	}

	var choques []Choque
	if miembro {
		rs, err := q.StatsChoques(ctx, store.StatsChoquesParams{ProjectID: project, DesdeMs: desde.UnixMilli(), Tope: TopeChoques})
		if err != nil {
			return c, fmt.Errorf("estadísticas: choques: %w", err)
		}
		c.ChoquesCortado = len(rs) == TopeChoques
		for _, r := range rs {
			x := Choque{Agente: r.Agent}
			for _, p := range r.Paths {
				if d := Prefijo(p); !slices.Contains(x.Rutas, d) {
					x.Rutas = append(x.Rutas, d)
				}
			}
			choques = append(choques, x)
		}
	}
	c.Desglose = Desglosar(cambios, verdes, medirDesde, choques)
	if !miembro {
		c.Personas = Tabla{}
	}
	return c, nil
}

// Guardadas recuerda un rato las cifras ya calculadas y junta las peticiones iguales que llegan a la vez. El valor cero sirve.
type Guardadas struct {
	mu sync.Mutex
	m  map[string]*guardada
}

type guardada struct {
	listo chan struct{}
	hasta time.Time
	c     Cifras
	err   error
}

const topeGuardadas = 200

// Cargar es Cargar con memoria. La clave separa a miembros de quien no lo es.
func (g *Guardadas) Cargar(ctx context.Context, q store.Querier, project uuid.UUID, dias int, miembro bool, now time.Time) (Cifras, error) {
	key := fmt.Sprintf("%s:%d:%t", project, dias, miembro)
	g.mu.Lock()
	if e := g.m[key]; e != nil && (e.hasta.IsZero() || now.Before(e.hasta)) {
		g.mu.Unlock()
		select {
		case <-e.listo:
			return e.c, e.err
		case <-ctx.Done():
			return Cifras{}, ctx.Err()
		}
	}
	if g.m == nil || len(g.m) >= topeGuardadas {
		g.m = map[string]*guardada{}
	}
	e := &guardada{listo: make(chan struct{})}
	g.m[key] = e
	g.mu.Unlock()

	// Otros esperan este cálculo: que quien lo empezó se vaya no se lo estropea.
	load, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	e.c, e.err = Cargar(load, q, project, Desde(now, dias), miembro)
	g.mu.Lock()
	e.hasta = now.Add(Vigencia)
	if e.err != nil && g.m[key] == e {
		delete(g.m, key)
	}
	g.mu.Unlock()
	close(e.listo)
	return e.c, e.err
}
