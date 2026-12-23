package web

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/estadisticas"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/trunks"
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

const tramosAncho = 1000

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

var mesesCortos = [...]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}

func diaCorto(t time.Time) string {
	t = t.UTC()
	return strconv.Itoa(t.Day()) + " " + mesesCortos[t.Month()-1]
}

// pctTexto da «97,3 %»: trunca a un decimal para no redondear un tronco con incidentes hasta «100 %».
func pctTexto(p float64) string {
	p = math.Floor(p*10) / 10
	if p == math.Trunc(p) {
		return strconv.Itoa(int(p)) + " %"
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', 1, 64), ".", ",", 1) + " %"
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if t := strings.TrimSpace(r.URL.Query().Get("tronco")); t != "" && t != trunks.Principal {
		s.statsTronco(w, r, ref, u, t)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "estadisticas", "Estadísticas", Crumb{Label: "Estadísticas"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	dias, _ := strconv.Atoi(r.URL.Query().Get("dias"))
	dias = estadisticas.Rango(dias)
	s.touch(ref)
	s.refreshInline(ctx, ref.Project, pg.Status.Tip)
	p := ref.Project
	miembro := s.isMember(ctx, p, u) // lo que no ha entrado y quién hizo cuánto es de los miembros
	if r.URL.Query().Get("formato") == "csv" {
		if r.URL.Query().Get("tabla") == "revision" {
			s.revisionCSV(w, r, p, dias, miembro)
			return
		}
		now := time.Now()
		c, err := s.cifras.Cargar(ctx, s.q, p.ID, dias, miembro, now, nil)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		estadisticas.ServirCSV(w, p.Slug+"-"+strconv.Itoa(dias)+"d", c, now)
		return
	}
	d, err := memo(s.cache, fmt.Sprintf("estad:%s:%d:%t", p.ID, dias, miembro), 5*time.Second, func() (StatsData, error) {
		return s.loadStats(ctx, p, dias, miembro, time.Now())
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := StatsVM{Page: pg, StatsData: d}
	for _, n := range estadisticas.Rangos {
		vm.Rangos = append(vm.Rangos, RangoLink{Dias: n, Href: ref.Base() + "/estadisticas?dias=" + strconv.Itoa(n), Actual: n == dias})
	}
	if miembro {
		if rv, err := s.revisionDe(r, p, dias); err != nil {
			s.logErr(r, err)
		} else {
			vm.Revision = &rv
		}
		if e, err := s.esperandoDe(r, p); err != nil {
			s.logErr(r, err)
		} else {
			vm.Esperando = &e
		}
	}
	if miembro && !p.IssuesOff && s.issues != nil {
		if top, err := s.issues.TopCosts(ctx, convProject(ref), dias); err != nil {
			s.logErr(r, err)
		} else {
			vm.Costs = &top
		}
	}
	s.render(w, r, http.StatusOK, statsPage(vm))
}

// statsTronco son las estadísticas de un tronco que no es principal: solo las de sus cambios.
func (s *Server) statsTronco(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, nombre string) {
	ctx, ref, ok := s.scopeTrunk(w, r, ref, nombre)
	if !ok {
		return
	}
	p := ref.Project
	t, _, err := s.trunkInfo(ctx, p, nombre)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	dias, _ := strconv.Atoi(r.URL.Query().Get("dias"))
	dias = estadisticas.Rango(dias)
	now := time.Now()
	c, err := s.cifras.Cargar(ctx, s.q, p.ID, dias, s.isMember(ctx, p, u), now, estadisticas.OtroTronco(s.jd, p.JigdProject, t))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if r.URL.Query().Get("formato") == "csv" {
		estadisticas.ServirCSV(w, p.Slug+c.Sufijo()+"-"+strconv.Itoa(dias)+"d", c, now)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "estadisticas", "Estadísticas de "+nombre,
		Crumb{Label: "Estadísticas", Href: ref.Base() + "/estadisticas"}, Crumb{Label: nombre})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	dd := estadisticas.LandsPorDia(c.Desde, now, c.PorDia)
	vm := StatsVM{Page: pg, StatsData: StatsData{Dias: dias, Now: now, Inicio: c.Desde, Cifras: c, LandsDia: graficoLands(dd)}}
	vm.Lands = vm.LandsDia.Total
	for _, n := range estadisticas.Rangos {
		href := ref.Base() + "/estadisticas?tronco=" + url.QueryEscape(nombre) + "&dias=" + strconv.Itoa(n)
		vm.Rangos = append(vm.Rangos, RangoLink{Dias: n, Href: href, Actual: n == dias})
	}
	s.render(w, r, http.StatusOK, statsTroncoPage(vm))
}

func (s *Server) loadStats(ctx context.Context, p store.Project, dias int, miembro bool, now time.Time) (StatsData, error) {
	v, err := memo(s.cache, "verifyfull:"+jigKey(p), 3*time.Second, func() (jigd.VerifyFull, error) { return s.jd.VerifyFull(ctx, p.JigdProject) })
	if err != nil {
		return StatsData{}, err
	}
	desde := estadisticas.Desde(now, dias)
	d := StatsData{Dias: dias, Enabled: v.Enabled, Now: now, Inicio: desde}
	if d.Jig, err = s.jd.Stats(ctx, p.JigdProject, strconv.Itoa(dias)+"d"); err != nil {
		slog.Warn("estadísticas: stats de jig", "proyecto", p.JigdProject, "error", err)
		d.SinJig = true
	}

	var primero time.Time
	if f, err := s.q.StatsFirstTrunk(ctx, p.ID); err == nil && f.Valid {
		primero = f.Time
	}
	if d.Cifras, err = s.cifras.Cargar(ctx, s.q, p.ID, dias, miembro, now, nil); err != nil {
		return StatsData{}, err
	}
	dd := estadisticas.LandsPorDia(desde, now, d.Cifras.PorDia)
	for _, x := range dd {
		d.Lands += x.Lands
	}
	d.LandsDia = graficoLands(dd)
	if !v.Enabled {
		return d, nil
	}

	ivs := estadisticas.IntervalosDeVerify(v)
	d.Verde = estadisticas.TiempoEnVerde(desde, now, primero, ivs)
	if d.Verde.Hay && v.Green == nil && v.GreenFull == nil { // sin incidentes no es lo mismo que en verde
		d.Verde.Hay, d.SinVerde = false, true
	}
	if d.Verde.Hay {
		d.VerdePct = pctTexto(d.Verde.Pct)
	}
	d.Recup = estadisticas.TiempoDeRecuperacion(desde, ivs)
	d.RecupMedia, d.RecupMax = fmtDur(d.Recup.Media.Milliseconds()), fmtDur(d.Recup.Maximo.Milliseconds())
	d.Linea = lineaRota(d.Verde, now, ivs)
	d.Incidentes, d.NIncidentes = incidentesDelRango(v, desde, now)
	d.Roto = fmtRoto(d.Verde.Roto.Milliseconds(), d.NIncidentes)

	pruebas := make([]estadisticas.Prueba, 0, len(v.TestHistory))
	for _, t := range v.TestHistory {
		pruebas = append(pruebas, estadisticas.Prueba{Nombre: t.Test, Fallos: t.Fails, Inestable: t.Unstable, Pasadas: t.FlakyPasses, Ultima: time.UnixMilli(t.LastMs)})
	}
	todas := estadisticas.PruebasQueFallan(desde, pruebas, 0)
	for i, t := range todas {
		if i == 10 {
			d.PruebasMas = len(todas) - 10
			break
		}
		d.Pruebas = append(d.Pruebas, TestRow{Name: t.Nombre, Fails: t.Fallos, Flaky: t.Pasadas, Unstable: t.Inestable, Last: t.Ultima})
	}
	if rs, err := memo(s.cache, "runs:"+jigKey(p)+":max", 5*time.Second, func() (jigd.Runs, error) { return s.jd.Runs(ctx, p.JigdProject, 200, 0) }); err == nil {
		cs := make([]estadisticas.Corrida, 0, len(rs.Runs))
		for _, ru := range rs.Runs {
			cs = append(cs, estadisticas.Corrida{Fin: time.UnixMilli(ru.FinishedMs), OK: ru.OK, Fail: ru.Counts.Fail, Flaky: ru.Counts.Flaky})
		}
		d.Corridas = estadisticas.ResumirCorridas(desde, now, cs)
		d.CorridasG = graficoCorridas(d.Corridas)
		if rs.NextBefore != nil && len(rs.Runs) > 0 && !time.UnixMilli(rs.Runs[len(rs.Runs)-1].FinishedMs).Before(desde) {
			d.Truncadas = true
		}
	}
	return d, nil
}

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// incidentesDelRango lista los incidentes que tocaron el rango, el más reciente primero, y cuántos fueron.
func incidentesDelRango(v jigd.VerifyFull, desde, now time.Time) ([]IncidenteFila, int) {
	var out []IncidenteFila
	if in := v.Incident; in != nil {
		out = append(out, IncidenteFila{ID: in.ID, Razon: reasonLabel(in.Reason), Abierto: time.UnixMilli(in.OpenedMs), Duracion: fmtDur(now.UnixMilli() - in.OpenedMs)})
	}
	for _, h := range v.History {
		if h.ClosedMs == 0 || time.UnixMilli(h.ClosedMs).Before(desde) {
			continue
		}
		f := IncidenteFila{ID: h.ID, Razon: reasonLabel(h.Reason), Abierto: time.UnixMilli(h.OpenedMs), Duracion: fmtDur(h.ClosedMs - h.OpenedMs), Cerrado: true}
		if h.ClosedBy != nil {
			f.ClosedBy = *h.ClosedBy
		}
		out = append(out, f)
	}
	n := len(out)
	// el abierto va primero; el historial de jig viene del más antiguo al más nuevo y se invierte (sin tocar el abierto, si lo hay)
	ini := 0
	if v.Incident != nil {
		ini = 1
	}
	for i, j := ini, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out, n
}

// lineaRota convierte los incidentes en tramos de una franja de ancho tramosAncho que va de v.Desde a ahora.
func lineaRota(v estadisticas.Verde, now time.Time, ivs []estadisticas.Intervalo) []Tramo {
	if !v.Hay || v.Total <= 0 {
		return nil
	}
	var out []Tramo
	for _, iv := range ivs {
		a, b := iv.Inicio, iv.Fin
		if b.IsZero() {
			b = now
		}
		if a.Before(v.Desde) {
			a = v.Desde
		}
		if b.After(now) {
			b = now
		}
		if !b.After(a) {
			continue
		}
		x := int(float64(a.Sub(v.Desde)) / float64(v.Total) * tramosAncho)
		w := int(math.Ceil(float64(b.Sub(a)) / float64(v.Total) * tramosAncho))
		if w < 6 {
			w = 6 // un incidente corto sigue siendo visible
		}
		if x+w > tramosAncho {
			x = tramosAncho - w
		}
		out = append(out, Tramo{X: x, W: w, Titulo: "Roto del " + diaCorto(a) + " al " + diaCorto(b) + " (" + fmtDur(b.Sub(a).Milliseconds()) + ")"})
	}
	return out
}

const (
	grafAlto  = 64
	grafPaso  = 10
	grafAncho = 7
)

// barras escala una serie a barras de altura entera. Una serie en cero deja solo la línea de base.
func barras(vals []int, max, paso, ancho int, titulo func(i int) string, clase func(i int) string) []Barra {
	out := make([]Barra, 0, len(vals))
	for i, v := range vals {
		h := 0
		if v > 0 {
			h = v * (grafAlto - 4) / max
			if h < 3 {
				h = 3
			}
		}
		out = append(out, Barra{X: i * paso, Y: grafAlto - h, W: ancho, H: h, Titulo: titulo(i), Clase: clase(i)})
	}
	return out
}

func graficoLands(dd []estadisticas.Dia) Grafico {
	vals := make([]int, len(dd))
	total, pico := 0, 0
	for i, x := range dd {
		vals[i] = x.Lands
		total += x.Lands
		if x.Lands > vals[pico] {
			pico = i
		}
	}
	m := estadisticas.Max(vals)
	g := Grafico{W: len(dd)*grafPaso - (grafPaso - grafAncho), H: grafAlto, Total: total}
	if len(dd) == 0 {
		return g
	}
	g.Barras = barras(vals, m, grafPaso, grafAncho, func(i int) string {
		return diaCorto(dd[i].Dia) + ": " + plural(dd[i].Lands, "land", "lands")
	}, func(int) string { return "barra" })
	g.Desde, g.Hasta = diaCorto(dd[0].Dia), diaCorto(dd[len(dd)-1].Dia)
	g.Resumen = fmt.Sprintf("Lands por día del %s al %s: %s en total", g.Desde, g.Hasta, plural(total, "land", "lands"))
	if total > 0 {
		g.Pico = fmt.Sprintf("%s el %s", plural(vals[pico], "land", "lands"), diaCorto(dd[pico].Dia))
		g.Resumen += "; el máximo, " + g.Pico
	}
	return g
}

func graficoCorridas(c estadisticas.Corridas) Grafico {
	if !c.Hay {
		return Grafico{}
	}
	vals := make([]int, len(c.Puntos))
	rojas := 0
	for i, p := range c.Puntos {
		vals[i] = p.Fail + p.Flaky
		if !p.OK {
			rojas++
			if vals[i] == 0 {
				vals[i] = 1
			}
		}
	}
	m := estadisticas.Max(vals)
	huecos := max(len(vals), 24) // pocas corridas no se estiran hasta ocupar todo el ancho
	g := Grafico{W: huecos*grafPaso - (grafPaso - grafAncho), H: grafAlto}
	g.Barras = barras(vals, m, grafPaso, grafAncho, func(i int) string {
		p := c.Puntos[i]
		estado := "en verde"
		if !p.OK {
			estado = "en rojo"
		}
		return diaCorto(p.Fin) + ", corrida " + estado + ": " + plural(p.Fail, "fallo", "fallos") + ", " + plural(p.Flaky, "inestable", "inestables")
	}, func(i int) string {
		if !c.Puntos[i].OK {
			return "barra-rev"
		}
		return "barra-aviso"
	})
	g.Resumen = fmt.Sprintf("Fallos e inestables de %s del %s al %s; %d en rojo", plural(len(vals), "corrida", "corridas"), diaCorto(c.Puntos[0].Fin), diaCorto(c.Puntos[len(c.Puntos)-1].Fin), rojas)
	return g
}

func (d StatsData) enlaceAgente(base, agent string) string {
	return base + "/tronco?agente=" + url.QueryEscape(agent)
}

// pctSinSigno da un decimal con coma: 1,5.
func pctSinSigno(x float64) string {
	return strings.Replace(strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64), ".", ",", 1)
}

// minCambiosTasa son los cambios entrados a partir de los cuales un porcentaje dice algo; por debajo se da solo la cuenta.
const minCambiosTasa = 10

// revertidosTexto es «2 de 25 (8 %)», sin porcentaje cuando hay pocos cambios o ninguno revertido.
func revertidosTexto(reverted, entered int) string {
	t := strconv.Itoa(reverted) + " de " + strconv.Itoa(entered)
	if reverted > 0 && entered >= minCambiosTasa {
		t += " (" + pctTexto(float64(reverted)*100/float64(entered)) + ")"
	}
	return t
}

// tendenciaTexto compara los últimos 7 días con los 30 anteriores; `up` es que se revierte más.
func tendenciaTexto(dir string) string {
	switch dir {
	case "up":
		return "se revierte más"
	case "down":
		return "se revierte menos"
	case "flat":
		return "sin cambio"
	}
	return "pocos datos"
}

// filasTasa son las filas que se enseñan de una tabla de `stats` y cuántas quedan fuera.
func (d StatsData) filasTasa(dim string) ([]jigd.StatsGroup, int) {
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
func (d StatsData) hayReversiones() bool {
	return d.Jig.Totals.Reverted > 0 || d.Jig.Totals.Incidents > 0
}
