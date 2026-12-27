package vbase

import (
	"jighub/internal/estadisticas"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"net/url"
	"slices"
	"strings"
	"time"
)

// RangoLink es una opción del selector de rango (7, 30 o 90 días).
type RangoLink struct {
	Dias   int
	Href   string
	Actual bool
}

// Barra es una barra de un gráfico en SVG, ya en coordenadas del viewBox.
type Barra struct {
	X, Y, W, H int
	Titulo     string
	Clase      string
}

// Grafico es un gráfico de barras sin librerías: SVG con una barra por día, semana o corrida.
type Grafico struct {
	W, H    int
	Barras  []Barra
	Resumen string // lo que leen los lectores de pantalla
	Desde   string // etiqueta del extremo izquierdo
	Hasta   string
	Total   int    // suma de la serie
	Pico    string // «57 lands el 21 dic»; vacío si la serie es cero
	Valores []int  // la cifra de cada barra, para escribirla debajo cuando hay pocas
}

// Tramo es un tramo roto de la línea de tiempo del verde, en el viewBox de ancho tramosAncho.
type Tramo struct {
	X, W   int
	Titulo string
}

// IncidenteFila es un incidente que tocó el rango.
type IncidenteFila struct {
	ID       int64
	Razon    string
	Abierto  time.Time
	Duracion string
	Cerrado  bool
	ClosedBy uint64
}

// StatsData es todo lo calculado de una pantalla de estadísticas; se guarda unos segundos en la memoria.
type StatsData struct {
	Inicio      time.Time // primer día del rango
	Dias        int
	Enabled     bool
	Now         time.Time
	Verde       estadisticas.Verde
	VerdePct    string
	SinVerde    bool // hay tronco, pero ningún cambio ha pasado las pruebas
	Roto        string
	Incidentes  []IncidenteFila
	NIncidentes int
	Recup       estadisticas.Recuperacion
	RecupMedia  string
	RecupMax    string
	Lands       int
	Linea       []Tramo
	LandsDia    Grafico
	Corridas    estadisticas.Corridas
	CorridasG   Grafico
	Pruebas     []TestRow
	PruebasMas  int        // inestables o con fallos que no caben en la lista
	Jig         jigd.Stats // reversión por agente y modelo, tal como la calcula jig (`stats`)
	SinJig      bool       // jig no respondió `stats`
	SinCorridas bool       // no se pudieron leer las corridas
	Truncadas   bool       // jig devolvió el máximo de corridas y la más antigua cae dentro del rango
	Cifras      estadisticas.Cifras
}

// StatsVM es el dato de la pantalla Estadísticas.
type StatsVM struct {
	Page
	StatsData
	Rangos []RangoLink
	Costs  *issues.CostTop // los issues más caros; solo para miembros (coste.go)
	// Revision es cuánto se mira lo que entra; solo para miembros (estadisticas_revision.go).
	Revision *estadisticas.Revision
	// Esperando son las propuestas que más llevan paradas; solo para miembros.
	Esperando *estadisticas.Esperando
}

func (d StatsData) EnlaceAgente(base, agent string) string {
	return base + "/tronco?agente=" + url.QueryEscape(agent)
}

// filasTasa son las filas que se enseñan de una tabla de `stats` y cuántas quedan fuera.
func (d StatsData) FilasTasa(dim string) ([]jigd.StatsGroup, int) {
	t := d.Jig.Tables[dim]
	g := t.Groups
	if len(g) > 15 {
		g = g[:15]
	}
	g = slices.Clone(g) // por nombre: la tabla no clasifica a nadie
	slices.SortFunc(g, func(a, b jigd.StatsGroup) int { return strings.Compare(a.Key, b.Key) })
	return g, t.TotalGroups - len(g)
}

// hayReversiones dice si en el tramo hay algo que comparar.
func (d StatsData) HayReversiones() bool {
	return d.Jig.Totals.Reverted > 0 || d.Jig.Totals.Incidents > 0
}
