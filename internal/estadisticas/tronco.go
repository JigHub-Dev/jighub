package estadisticas

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Los troncos que no son principal no están en el índice de jighub: sus cambios se leen de jig. Leerlos pide lo mismo que
// principal (poder leer el proyecto). No hay carpetas (habría que pedir a jig el diff de cada cambio), ni verde ni choques
// (jighub solo anota las corridas y los choques de principal).

// Tronco es otro tronco del que se piden las cifras.
type Tronco struct {
	Nombre string
	// Origen es el @N del que nació: lo anterior es historia heredada y no cuenta.
	Origen uint64

	jd       *jigd.Client
	proyecto string // el nombre en jig
}

// OtroTronco prepara la lectura de t, que jig ya ha dicho que existe en proyecto.
func OtroTronco(jd *jigd.Client, proyecto string, t jigd.TrunkInfo) *Tronco {
	o := &Tronco{Nombre: t.Name, jd: jd, proyecto: proyecto}
	if t.Origin != nil {
		o.Origen = t.Origin.Tx
	}
	return o
}

// paginaTronco es lo que se pide a jig de una vez.
const paginaTronco = 1000

// CargarTronco es Cargar para un tronco que no es principal.
func CargarTronco(ctx context.Context, q store.Querier, project uuid.UUID, t Tronco, desde time.Time, miembro bool) (Cifras, error) {
	c := Cifras{Desde: desde, Miembro: miembro, Tronco: t.Nombre}
	var entradas []entrada
	var antes uint64
	for {
		pg, err := t.jd.LogQuery(jigd.WithTrunk(ctx, t.Nombre), t.proyecto, jigd.LogQuery{
			Since: strconv.FormatInt(desde.UnixMilli(), 10), Before: antes, Limit: paginaTronco})
		if err != nil {
			return c, fmt.Errorf("estadísticas: tronco %s: %w", t.Nombre, err) // idioma: no (va al registro)
		}
		for _, r := range pg.Records {
			if r.Tx <= t.Origen {
				continue
			}
			e := entrada{Tx: int64(r.Tx), Kind: r.IndexKind(), Agent: r.Agent, Human: r.Human, At: r.Time()}
			if r.Kind.Of != nil {
				of := int64(*r.Kind.Of)
				e.OfTx = &of
			}
			entradas = append(entradas, e)
		}
		if !pg.More || pg.NextBefore == nil || *pg.NextBefore <= t.Origen+1 {
			break
		}
		if antes > 0 && *pg.NextBefore >= antes {
			return c, fmt.Errorf("estadísticas: tronco %s: la historia quedó incompleta, no avanza de página (@%d)", t.Nombre, *pg.NextBefore) // idioma: no (va al registro)
		}
		if len(entradas) >= TopeCambios {
			c.Recortado = true
			break
		}
		antes = *pg.NextBefore
	}
	cambios, txs := c.reunir(entradas)
	if miembro && len(txs) > 0 {
		cuentas, err := q.StatsCuentasDeTronco(ctx, store.StatsCuentasDeTroncoParams{ProjectID: project, Trunk: t.Nombre, Txs: txs})
		if err != nil {
			return c, fmt.Errorf("estadísticas: autores: %w", err) // idioma: no (va al registro)
		}
		for _, a := range cuentas {
			firmar(cambios, a.Tx, a.Cuenta)
		}
	}
	c.Desglose = Desglosar(cambios, nil, time.Time{}, nil)
	c.Ruta = Tabla{}
	if !miembro {
		c.Personas = Tabla{}
	}
	return c, nil
}

// Sufijo distingue el archivo de otro tronco; vacío en principal. El nombre de un tronco puede llevar «/».
func (c Cifras) Sufijo() string {
	if c.Tronco == "" {
		return ""
	}
	return "-" + strings.ReplaceAll(c.Tronco, "/", "~")
}
