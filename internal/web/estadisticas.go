package web

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/db"
	"jighub/internal/estadisticas"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

const tramosAncho = 1000

func (s *Server) stats(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if t := strings.TrimSpace(r.URL.Query().Get("tronco")); t != "" && t != trunks.Principal {
		s.statsTronco(w, r, ref, u, t)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "estadisticas", textos.OrgCEstadisticas.T(ctx), vbase.Crumb{Label: textos.OrgCEstadisticas.T(ctx)})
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
	// El panel, la revisión, lo que espera y los costes no dependen unos de otros: se leen a la vez (db.Juntas).
	var d vbase.StatsData
	var rv estadisticas.Revision
	var esp estadisticas.Esperando
	var top issues.CostTop
	var errRv, errEsp, errTop error
	conCostes := miembro && !p.IssuesOff && s.issues != nil
	lecturas := []func(context.Context) error{func(ctx context.Context) (err error) {
		// El idioma va en la clave: StatsData lleva textos ya escritos.
		d, err = memo(s.cache, fmt.Sprintf("estad:%s:%d:%t:%s", p.ID, dias, miembro, idioma.Actual(ctx)), 5*time.Second, func() (vbase.StatsData, error) {
			return s.loadStats(ctx, p, dias, miembro, time.Now())
		})
		return err
	}}
	if miembro {
		lecturas = append(lecturas,
			func(ctx context.Context) error { rv, errRv = s.revisionDe(r.WithContext(ctx), p, dias); return nil },
			func(ctx context.Context) error { esp, errEsp = s.esperandoDe(r.WithContext(ctx), p); return nil })
	}
	if conCostes {
		lecturas = append(lecturas, func(ctx context.Context) error {
			top, errTop = s.issues.TopCosts(ctx, convProject(ref), dias)
			return nil
		})
	}
	if err := db.Juntas(ctx, lecturas...); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vbase.StatsVM{Page: pg, StatsData: d}
	for _, n := range estadisticas.Rangos {
		vm.Rangos = append(vm.Rangos, vbase.RangoLink{Dias: n, Href: ref.Base() + "/estadisticas?dias=" + strconv.Itoa(n), Actual: n == dias})
	}
	if miembro {
		if errRv != nil {
			s.logErr(r, errRv)
		} else {
			vm.Revision = &rv
		}
		if errEsp != nil {
			s.logErr(r, errEsp)
		} else {
			vm.Esperando = &esp
		}
	}
	if conCostes {
		if errTop != nil {
			s.logErr(r, errTop)
		} else {
			vm.Costs = &top
		}
	}
	s.render(w, r, http.StatusOK, vadmin.StatsPage(vm))
}

// statsTronco son las estadísticas de un tronco que no es principal: solo las de sus cambios.
func (s *Server) statsTronco(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, nombre string) {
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
	pg, err := s.projectPage(ctx, ref, u, "estadisticas", textos.OrgCEstadisticasDe.T(ctx, nombre),
		vbase.Crumb{Label: textos.OrgCEstadisticas.T(ctx), Href: ref.Base() + "/estadisticas"}, vbase.Crumb{Label: nombre})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	dd := estadisticas.LandsPorDia(c.Desde, now, c.PorDia)
	vm := vbase.StatsVM{Page: pg, StatsData: vbase.StatsData{Dias: dias, Now: now, Inicio: c.Desde, Cifras: c, LandsDia: graficoLands(ctx, dd)}}
	vm.Lands = vm.LandsDia.Total
	for _, n := range estadisticas.Rangos {
		href := ref.Base() + "/estadisticas?tronco=" + url.QueryEscape(nombre) + "&dias=" + strconv.Itoa(n)
		vm.Rangos = append(vm.Rangos, vbase.RangoLink{Dias: n, Href: href, Actual: n == dias})
	}
	s.render(w, r, http.StatusOK, vadmin.StatsTroncoPage(vm))
}

func (s *Server) loadStats(ctx context.Context, p store.Project, dias int, miembro bool, now time.Time) (vbase.StatsData, error) {
	v, err := memo(s.cache, "verifyfull:"+s.llave(ctx, p), 3*time.Second, func() (jigd.VerifyFull, error) { return s.jd.VerifyFull(ctx, p.JigdProject) })
	if err != nil {
		return vbase.StatsData{}, err
	}
	desde := estadisticas.Desde(now, dias)
	d := vbase.StatsData{Dias: dias, Enabled: v.Enabled, Now: now, Inicio: desde}
	if d.Jig, err = s.jd.Stats(ctx, p.JigdProject, strconv.Itoa(dias)+"d"); err != nil {
		slog.Warn("estadísticas: stats de jig", "proyecto", p.JigdProject, "error", err)
		d.SinJig = true
	}

	var primero time.Time
	if f, err := s.q.StatsFirstTrunk(ctx, p.ID); err == nil && f.Valid {
		primero = f.Time
	}
	if d.Cifras, err = s.cifras.Cargar(ctx, s.q, p.ID, dias, miembro, now, nil); err != nil {
		return vbase.StatsData{}, err
	}
	dd := estadisticas.LandsPorDia(desde, now, d.Cifras.PorDia)
	for _, x := range dd {
		d.Lands += x.Lands
	}
	d.LandsDia = graficoLands(ctx, dd)
	if !v.Enabled {
		return d, nil
	}

	ivs := estadisticas.IntervalosDeVerify(v)
	d.Verde = estadisticas.TiempoEnVerde(desde, now, primero, ivs)
	if d.Verde.Hay && v.Green == nil && v.GreenFull == nil { // sin incidentes no es lo mismo que en verde
		d.Verde.Hay, d.SinVerde = false, true
	}
	if d.Verde.Hay {
		d.VerdePct = vadmin.PctTextoIn(ctx, d.Verde.Pct)
	}
	d.Recup = estadisticas.TiempoDeRecuperacion(desde, ivs)
	d.RecupMedia = vadmin.DurIn(ctx, vbase.FmtDur(d.Recup.Media.Milliseconds()))
	d.RecupMax = vadmin.DurIn(ctx, vbase.FmtDur(d.Recup.Maximo.Milliseconds()))
	d.Linea = lineaRota(ctx, d.Verde, now, ivs)
	d.Incidentes, d.NIncidentes = incidentesDelRango(v, desde, now)
	for i := range d.Incidentes {
		d.Incidentes[i].Duracion = vadmin.DurIn(ctx, d.Incidentes[i].Duracion)
	}
	d.Roto = fmtRotoIn(ctx, d.Verde.Roto.Milliseconds(), d.NIncidentes)
	if d.NIncidentes == 0 {
		d.Roto = textos.OrgCSinIncidentesRoto.T(ctx)
	}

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
		d.Pruebas = append(d.Pruebas, vbase.TestRow{Name: t.Nombre, Fails: t.Fallos, Flaky: t.Pasadas, Unstable: t.Inestable, Last: t.Ultima})
	}
	if rs, err := memo(s.cache, "runs:"+s.llave(ctx, p)+":max", 5*time.Second, func() (jigd.Runs, error) { return s.jd.Runs(ctx, p.JigdProject, 200, 0) }); err == nil {
		cs := make([]estadisticas.Corrida, 0, len(rs.Runs))
		for _, ru := range rs.Runs {
			cs = append(cs, estadisticas.Corrida{Fin: time.UnixMilli(ru.FinishedMs), OK: ru.OK, Fail: ru.Counts.Fail, Flaky: ru.Counts.Flaky})
		}
		d.Corridas = estadisticas.ResumirCorridas(desde, now, cs)
		d.CorridasG = graficoCorridas(ctx, d.Corridas)
		if rs.NextBefore != nil && len(rs.Runs) > 0 && !time.UnixMilli(rs.Runs[len(rs.Runs)-1].FinishedMs).Before(desde) {
			d.Truncadas = true
		}
	} else {
		slog.Warn("estadísticas: corridas de jig", "proyecto", p.JigdProject, "error", err)
		d.SinCorridas = true
	}
	return d, nil
}

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// incidentesDelRango lista los incidentes que tocaron el rango, el más reciente primero, y cuántos fueron.
func incidentesDelRango(v jigd.VerifyFull, desde, now time.Time) ([]vbase.IncidenteFila, int) {
	var out []vbase.IncidenteFila
	if in := v.Incident; in != nil {
		out = append(out, vbase.IncidenteFila{ID: in.ID, Razon: vcuentas.ReasonLabel(in.Reason), Abierto: time.UnixMilli(in.OpenedMs), Duracion: vbase.FmtDur(now.UnixMilli() - in.OpenedMs)})
	}
	for _, h := range v.History {
		if h.ClosedMs == 0 || time.UnixMilli(h.ClosedMs).Before(desde) {
			continue
		}
		f := vbase.IncidenteFila{ID: h.ID, Razon: vcuentas.ReasonLabel(h.Reason), Abierto: time.UnixMilli(h.OpenedMs), Duracion: vbase.FmtDur(h.ClosedMs - h.OpenedMs), Cerrado: true}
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
func lineaRota(ctx context.Context, v estadisticas.Verde, now time.Time, ivs []estadisticas.Intervalo) []vbase.Tramo {
	if !v.Hay || v.Total <= 0 {
		return nil
	}
	var out []vbase.Tramo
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
		out = append(out, vbase.Tramo{X: x, W: w, Titulo: textos.OrgCRotoDelAl.T(ctx, vadmin.DiaCortoIn(ctx, a), vadmin.DiaCortoIn(ctx, b), vadmin.DurIn(ctx, vbase.FmtDur(b.Sub(a).Milliseconds())))})
	}
	return out
}

const (
	grafAlto  = 64
	grafPaso  = 10
	grafAncho = 7
)

// barras escala una serie a barras de altura entera. Una serie en cero deja solo la línea de base.
func barras(vals []int, max, paso, ancho int, titulo func(i int) string, clase func(i int) string) []vbase.Barra {
	out := make([]vbase.Barra, 0, len(vals))
	for i, v := range vals {
		h := 0
		if v > 0 {
			h = v * (grafAlto - 4) / max
			if h < 3 {
				h = 3
			}
		}
		out = append(out, vbase.Barra{X: i * paso, Y: grafAlto - h, W: ancho, H: h, Titulo: titulo(i), Clase: clase(i)})
	}
	return out
}

func graficoLands(ctx context.Context, dd []estadisticas.Dia) vbase.Grafico {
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
	g := vbase.Grafico{W: len(dd)*grafPaso - (grafPaso - grafAncho), H: grafAlto, Total: total}
	if len(dd) == 0 {
		return g
	}
	dia := func(t time.Time) string { return vadmin.DiaCortoIn(ctx, t) }
	g.Barras = barras(vals, m, grafPaso, grafAncho, func(i int) string {
		return dia(dd[i].Dia) + ": " + textos.OrgCNLands.T(ctx, dd[i].Lands)
	}, func(int) string { return "barra" })
	g.Desde, g.Hasta = dia(dd[0].Dia), dia(dd[len(dd)-1].Dia)
	g.Resumen = textos.OrgCLandsPorDiaResumen.T(ctx, g.Desde, g.Hasta, textos.OrgCNLands.T(ctx, total))
	if total > 0 {
		g.Pico = textos.OrgCPicoEl.T(ctx, textos.OrgCNLands.T(ctx, vals[pico]), dia(dd[pico].Dia))
		g.Resumen += "; " + textos.OrgCElMaximo.T(ctx, g.Pico)
	}
	return g
}

func graficoCorridas(ctx context.Context, c estadisticas.Corridas) vbase.Grafico {
	if !c.Hay {
		return vbase.Grafico{}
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
	g := vbase.Grafico{W: huecos*grafPaso - (grafPaso - grafAncho), H: grafAlto}
	dia := func(t time.Time) string { return vadmin.DiaCortoIn(ctx, t) }
	g.Barras = barras(vals, m, grafPaso, grafAncho, func(i int) string {
		p := c.Puntos[i]
		texto := textos.OrgCCorridaVerde
		if !p.OK {
			texto = textos.OrgCCorridaRoja
		}
		return texto.T(ctx, dia(p.Fin), textos.OrgCNFallos.T(ctx, p.Fail), textos.OrgCNInestables.T(ctx, p.Flaky))
	}, func(i int) string {
		if !c.Puntos[i].OK {
			return "barra-rev"
		}
		return "barra-aviso"
	})
	g.Resumen = textos.OrgCResumenCorridas.T(ctx, textos.OrgCNCorridas.T(ctx, len(vals)), dia(c.Puntos[0].Fin), dia(c.Puntos[len(c.Puntos)-1].Fin)) +
		"; " + textos.OrgCNEnRojo.T(ctx, rojas)
	return g
}
