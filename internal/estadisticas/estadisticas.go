// Package estadisticas hace los cálculos de la pantalla «Estadísticas» del proyecto: tiempo en verde, recuperación,
// reversiones por semana, lands por día y tendencia de las corridas. No toca la red ni la base: recibe datos ya leídos
// (los incidentes de jig, las filas del índice del tronco, las corridas) y devuelve cifras que se pueden probar sin servidor.
package estadisticas

import (
	"sort"
	"time"
)

// Rangos que ofrece la pantalla, en días.
var Rangos = []int{7, 30, 90}

// RangoPorDefecto es el que se usa sin parámetro o con uno que no está en Rangos.
const RangoPorDefecto = 30

// Rango normaliza el parámetro ?dias=.
func Rango(dias int) int {
	for _, r := range Rangos {
		if r == dias {
			return dias
		}
	}
	return RangoPorDefecto
}

// Dia00 es la medianoche UTC del día de t.
func Dia00(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Desde es el inicio de un rango de dias que termina hoy: la medianoche UTC de hace dias-1 días, de modo que «7 días» son
// hoy y los seis anteriores, los mismos siete días que dibuja el gráfico de lands.
func Desde(now time.Time, dias int) time.Time {
	return Dia00(now).AddDate(0, 0, -(dias - 1))
}

// Intervalo es un tramo con el tronco roto. Fin cero significa que sigue abierto.
type Intervalo struct {
	Inicio, Fin time.Time
	Cerrado     bool
}

func (iv Intervalo) fin(now time.Time) time.Time {
	if iv.Fin.IsZero() {
		return now
	}
	return iv.Fin
}

// TiempoRoto suma el tiempo roto dentro de [desde, now], sin contar dos veces los tramos que se solapan.
func TiempoRoto(desde, now time.Time, ivs []Intervalo) time.Duration {
	type tramo struct{ a, b time.Time }
	var ts []tramo
	for _, iv := range ivs {
		a, b := iv.Inicio, iv.fin(now)
		if a.Before(desde) {
			a = desde
		}
		if b.After(now) {
			b = now
		}
		if b.After(a) {
			ts = append(ts, tramo{a, b})
		}
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].a.Before(ts[j].a) })
	var total time.Duration
	var cur *tramo
	for i := range ts {
		t := ts[i]
		switch {
		case cur == nil:
			c := t
			cur = &c
		case !t.a.After(cur.b):
			if t.b.After(cur.b) {
				cur.b = t.b
			}
		default:
			total += cur.b.Sub(cur.a)
			c := t
			cur = &c
		}
	}
	if cur != nil {
		total += cur.b.Sub(cur.a)
	}
	return total
}

// Verde es el resumen del tiempo en verde de un rango.
type Verde struct {
	Desde   time.Time     // inicio efectivo: el del rango, o el primer land si el proyecto es más joven
	Total   time.Duration // de Desde a ahora
	Roto    time.Duration
	Pct     float64 // 0 a 100; solo vale si Hay
	Hay     bool    // hay tiempo observado (el proyecto ya tenía tronco en el rango)
	Abierto bool    // hay un incidente abierto ahora
}

// TiempoEnVerde calcula el verde del rango. primero es el momento del primer land del proyecto (cero si no tiene ninguno):
// antes de él no había tronco que estuviera en verde o roto, así que el rango empieza ahí.
func TiempoEnVerde(desde, now, primero time.Time, ivs []Intervalo) Verde {
	v := Verde{Desde: desde}
	if primero.IsZero() {
		return v
	}
	if primero.After(v.Desde) {
		v.Desde = primero
	}
	if !now.After(v.Desde) {
		return v
	}
	v.Total = now.Sub(v.Desde)
	v.Roto = TiempoRoto(v.Desde, now, ivs)
	if v.Roto > v.Total {
		v.Roto = v.Total
	}
	v.Pct = float64(v.Total-v.Roto) / float64(v.Total) * 100
	v.Hay = true
	for _, iv := range ivs {
		if iv.Fin.IsZero() {
			v.Abierto = true
		}
	}
	return v
}

// Recuperacion es el tiempo medio de recuperación de los incidentes que se cerraron dentro del rango.
type Recuperacion struct {
	N        int
	Media    time.Duration
	Maximo   time.Duration
	Abiertos int // incidentes abiertos ahora (no entran en la media)
}

// TiempoDeRecuperacion promedia apertura a cierre de los incidentes cerrados desde `desde`.
func TiempoDeRecuperacion(desde time.Time, ivs []Intervalo) Recuperacion {
	var r Recuperacion
	var suma time.Duration
	for _, iv := range ivs {
		if iv.Fin.IsZero() {
			r.Abiertos++
			continue
		}
		if !iv.Cerrado || iv.Fin.Before(desde) || iv.Fin.Before(iv.Inicio) {
			continue
		}
		d := iv.Fin.Sub(iv.Inicio)
		r.N++
		suma += d
		if d > r.Maximo {
			r.Maximo = d
		}
	}
	if r.N > 0 {
		r.Media = suma / time.Duration(r.N)
	}
	return r
}

// DiaFila es el conteo de un día (UTC) del índice del tronco.
type DiaFila struct {
	Dia   time.Time
	Lands int
}

// Dia es un día del gráfico de lands, también los días sin ninguno.
type Dia struct {
	Dia   time.Time
	Lands int
}

// LandsPorDia da un elemento por cada día de [desde, hoy], con ceros donde no hubo nada.
func LandsPorDia(desde, now time.Time, filas []DiaFila) []Dia {
	idx := map[time.Time]DiaFila{}
	for _, f := range filas {
		idx[Dia00(f.Dia)] = f
	}
	hoy := Dia00(now)
	var out []Dia
	for d := Dia00(desde); !d.After(hoy); d = d.AddDate(0, 0, 1) {
		f := idx[d]
		out = append(out, Dia{Dia: d, Lands: f.Lands})
	}
	return out
}

// Corrida es una corrida del verificador con sus conteos de pruebas.
type Corrida struct {
	Fin   time.Time
	OK    bool
	Fail  int
	Flaky int
}

// Corridas resume las corridas de un rango.
type Corridas struct {
	Total       int
	Rojas       int
	ConFlaky    int // corridas con alguna prueba inestable
	Hay         bool
	Mitad1      int       // % de corridas con inestables en la primera mitad del tiempo
	Mitad2      int       // y en la segunda
	TendenciaOK bool      // hay corridas en las dos mitades para comparar
	Puntos      []Corrida // las del rango, de la más antigua a la más reciente
}

// ResumirCorridas filtra las corridas desde `desde` y las ordena de la más antigua a la más nueva. La tendencia compara el
// porcentaje de corridas con pruebas inestables entre la primera y la segunda mitad del tiempo observado.
func ResumirCorridas(desde, now time.Time, cs []Corrida) Corridas {
	var r Corridas
	for _, c := range cs {
		if c.Fin.Before(desde) {
			continue
		}
		r.Puntos = append(r.Puntos, c)
	}
	sort.Slice(r.Puntos, func(i, j int) bool { return r.Puntos[i].Fin.Before(r.Puntos[j].Fin) })
	r.Total = len(r.Puntos)
	r.Hay = r.Total > 0
	if !r.Hay {
		return r
	}
	mitad := desde.Add(now.Sub(desde) / 2)
	var n1, n2, f1, f2 int
	for _, c := range r.Puntos {
		if !c.OK {
			r.Rojas++
		}
		if c.Flaky > 0 {
			r.ConFlaky++
		}
		if c.Fin.Before(mitad) {
			n1++
			if c.Flaky > 0 {
				f1++
			}
		} else {
			n2++
			if c.Flaky > 0 {
				f2++
			}
		}
	}
	if n1 > 0 && n2 > 0 {
		r.TendenciaOK = true
		r.Mitad1 = f1 * 100 / n1
		r.Mitad2 = f2 * 100 / n2
	}
	return r
}

// Prueba es una prueba que ha fallado alguna vez, tal como la cuenta jig.
type Prueba struct {
	Nombre    string
	Fallos    int
	Inestable bool
	Pasadas   int // veces que falló y pasó al reintentar
	Ultima    time.Time
}

// PruebasQueFallan devuelve las pruebas con actividad desde `desde`: primero las inestables y luego por fallos. limite 0 no recorta.
func PruebasQueFallan(desde time.Time, ps []Prueba, limite int) []Prueba {
	var out []Prueba
	for _, p := range ps {
		if p.Ultima.Before(desde) {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Inestable != b.Inestable {
			return a.Inestable
		}
		if a.Fallos+a.Pasadas != b.Fallos+b.Pasadas {
			return a.Fallos+a.Pasadas > b.Fallos+b.Pasadas
		}
		return a.Nombre < b.Nombre
	})
	if limite > 0 && len(out) > limite {
		out = out[:limite]
	}
	return out
}

// Pct es n sobre d como porcentaje entero; ok es falso si d es cero.
func Pct(n, d int) (int, bool) {
	if d <= 0 {
		return 0, false
	}
	return n * 100 / d, true
}

// Max da el mayor valor de una serie, para escalar las barras (mínimo 1).
func Max(xs []int) int {
	m := 1
	for _, x := range xs {
		if x > m {
			m = x
		}
	}
	return m
}
