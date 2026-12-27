package estadisticas

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"jighub/internal/textos"
)

// Cambio es un land del rango.
type Cambio struct {
	Tx        int64
	Agente    string
	Persona   string // vacío: nadie declarado ni vinculado
	Rutas     []string
	En        time.Time
	Revertido bool
}

// Verificada es una corrida en verde: hasta qué @N probó y cuándo terminó.
type Verificada struct {
	Fin time.Time
	Tip int64
}

// Choque es un `land` que no entró porque chocaba.
type Choque struct {
	Agente string
	Rutas  []string // las carpetas, sin repetir
}

// Fila son las cifras de un agente, una persona o una carpeta.
type Fila struct {
	Nombre     string
	Entraron   int
	EnVerde    int
	SinProbar  int // ni revertido ni cubierto por una corrida en verde
	Revertidos int
	Medidos    int           // cambios en verde de los que se sabe cuánto tardaron
	Mediana    time.Duration // del land a la primera corrida en verde
	Choques    int

	ultimo  int64
	tiempos []time.Duration
}

// Tabla son las filas en orden alfabético (no es una clasificación) y cuántas no caben.
type Tabla struct {
	Filas []Fila
	Mas   int
}

// Desglose es lo que sale de los cambios de un rango.
type Desglose struct {
	Total                   Fila
	Agentes, Personas, Ruta Tabla
}

// TopeFilas es lo que enseña cada tabla: las filas con actividad más reciente, ordenadas por nombre.
const TopeFilas = 50

// SinPersona agrupa los cambios sin persona declarada ni cuenta vinculada.
const SinPersona = "(sin persona)" // idioma: no (clave de la fila; NombreIn)

// Prefijo es la carpeta (dos niveles) de una ruta, la misma regla que StatsRutas.
func Prefijo(path string) string {
	p := strings.SplitN(path, "/", 3)
	switch len(p) {
	case 3:
		return p[0] + "/" + p[1] + "/"
	case 2:
		return p[0] + "/"
	}
	return "(raíz)" // idioma: no (clave de la fila; NombreIn)
}

// NombreIn es el nombre de una fila en el idioma de ctx: las dos que pone jighub se traducen.
func NombreIn(ctx context.Context, name string) string {
	switch name {
	case SinPersona:
		return textos.RevisionAgentesCifrasSinPersona.T(ctx)
	case Prefijo(""):
		return textos.RevisionAgentesCifrasRaiz.T(ctx)
	}
	return name
}

// Sesion es el nombre del agente sin sus subagentes, como los agrupa jig.
func Sesion(agent string) string {
	s, _, _ := strings.Cut(agent, "/")
	return s
}

// escalera se queda con las corridas que avanzan la punta probada, de la más antigua a la más nueva.
func escalera(vs []Verificada) []Verificada {
	vs = slices.Clone(vs)
	slices.SortFunc(vs, func(a, b Verificada) int { return a.Fin.Compare(b.Fin) })
	out := vs[:0]
	var tip int64
	for _, v := range vs {
		if v.Tip > tip {
			tip = v.Tip
			out = append(out, v)
		}
	}
	return out
}

// Desglosar cuenta los cambios y los choques. El tiempo hasta verde solo se mide en lo que entró desde medirDesde (antes puede
// haber corridas que jighub no vio, y saldría más largo de lo que fue); medirDesde cero: no se mide nada.
func Desglosar(cambios []Cambio, verdes []Verificada, medirDesde time.Time, choques []Choque) Desglose {
	esc := escalera(verdes)
	agentes, personas, rutas := map[string]*Fila{}, map[string]*Fila{}, map[string]*Fila{}
	fila := func(m map[string]*Fila, k string) *Fila {
		f := m[k]
		if f == nil {
			f = &Fila{Nombre: k}
			m[k] = f
		}
		return f
	}
	var total Fila
	for _, c := range cambios {
		var verde, medido bool
		var tardo time.Duration
		if i := sort.Search(len(esc), func(i int) bool { return esc[i].Tip >= c.Tx }); i < len(esc) && !c.Revertido {
			verde = true
			if !medirDesde.IsZero() && !c.En.Before(medirDesde) {
				medido, tardo = true, max(esc[i].Fin.Sub(c.En), 0)
			}
		}
		persona := c.Persona
		if persona == "" {
			persona = SinPersona
		}
		destinos := []*Fila{&total, fila(agentes, Sesion(c.Agente)), fila(personas, persona)}
		for _, r := range c.Rutas {
			destinos = append(destinos, fila(rutas, r))
		}
		for _, f := range destinos {
			f.Entraron++
			f.ultimo = max(f.ultimo, c.Tx)
			switch {
			case c.Revertido:
				f.Revertidos++
			case verde:
				f.EnVerde++
			default:
				f.SinProbar++
			}
			if medido {
				f.tiempos = append(f.tiempos, tardo)
			}
		}
	}
	for _, c := range choques {
		total.Choques++
		fila(agentes, Sesion(c.Agente)).Choques++
		for _, r := range c.Rutas {
			fila(rutas, r).Choques++
		}
	}
	cerrar(&total)
	return Desglose{Total: total, Agentes: tabla(agentes), Personas: tabla(personas), Ruta: tabla(rutas)}
}

func cerrar(f *Fila) {
	n := len(f.tiempos)
	if n == 0 {
		return
	}
	slices.Sort(f.tiempos)
	f.Medidos, f.Mediana = n, (f.tiempos[(n-1)/2]+f.tiempos[n/2])/2
	f.tiempos = nil
}

func tabla(m map[string]*Fila) Tabla {
	filas := make([]Fila, 0, len(m))
	for _, f := range m {
		cerrar(f)
		filas = append(filas, *f)
	}
	porNombre := func(a, b Fila) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Nombre), strings.ToLower(b.Nombre)), strings.Compare(a.Nombre, b.Nombre))
	}
	var t Tabla
	if len(filas) > TopeFilas {
		slices.SortFunc(filas, func(a, b Fila) int { return cmp.Or(cmp.Compare(b.ultimo, a.ultimo), porNombre(a, b)) })
		t.Mas, filas = len(filas)-TopeFilas, filas[:TopeFilas]
	}
	slices.SortFunc(filas, porNombre)
	t.Filas = filas
	return t
}
