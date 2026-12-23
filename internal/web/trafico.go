package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/trafico"
	"jighub/internal/web/ui"
)

// «Tráfico» del proyecto: cuántas visitas tuvieron sus páginas en los últimos 14 días, sin guardar quién las hizo
// (internal/trafico). La página y la API son de quien puede cambiar los ajustes del proyecto.

const (
	trafficFlushEvery = time.Minute
	trafficPurgeEvery = time.Hour
	trafficTimeout    = 20 * time.Second
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/trafico", s.project(s.projectTraffic))
	})
}

// navTraffic añade «Tráfico» junto a «Estadísticas».
func navTraffic(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "enjambre" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "trafico", Label: "Tráfico", Icon: "activity", Href: base + "/trafico"})
		}
	}
	return sections
}

// visitWriter anota con qué código se respondió.
type visitWriter struct {
	http.ResponseWriter
	code int
}

func (w *visitWriter) WriteHeader(code int) {
	if w.code == 0 && code >= 200 {
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *visitWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *visitWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *visitWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// countVisit devuelve el escritor con el que servir la página y lo que hay que llamar después: anota la visita si fue una
// persona y se le respondió 200 con una página. Ver la propia página de tráfico no cuenta.
func (s *Server) countVisit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (http.ResponseWriter, func()) {
	base := "/" + r.PathValue("org") + "/" + r.PathValue("proj")
	if s.traffic == nil || u != nil && u.Kind == "agent" || !trafico.FromPerson(r) || r.URL.Path == base+"/trafico" {
		return w, func() {}
	}
	vw := &visitWriter{ResponseWriter: w}
	return vw, func() {
		if vw.code != http.StatusOK || !isPage(vw.Header()) {
			return
		}
		s.traffic.Add(trafico.Visit{
			Project:  ref.Project.ID,
			Page:     trafico.Page(r.URL.Path, base),
			Referrer: trafico.Referrer(r.Referer(), s.cfg.BaseURL, s.cfg.SitesDomain, r.Host),
			IP:       clientIP(r),
			Agent:    r.UserAgent(),
		})
	}
}

// FlushTraffic suma a la base las visitas acumuladas en este proceso.
func (s *Server) FlushTraffic(ctx context.Context) {
	if s.traffic == nil {
		return
	}
	if err := s.traffic.Flush(rls.Maintenance(ctx, "volcar las cifras de tráfico de todos los proyectos"), s.q); err != nil {
		slog.Warn("tráfico: no se pudo volcar todo", "error", err)
	}
}

// PurgeTraffic borra las cifras de más de 14 días.
func (s *Server) PurgeTraffic(ctx context.Context) {
	if err := trafico.Purge(rls.Maintenance(ctx, "borrar las cifras de tráfico viejas"), s.q, time.Now()); err != nil {
		slog.Warn("tráfico: no se pudo borrar lo viejo", "error", err)
	}
}

// RunTraffic vuelca las visitas y borra lo viejo hasta que se cancele ctx. Corre en todos los procesos, no solo en el que hace
// el mantenimiento, porque cada uno acumula las suyas. El último volcado lo hace el apagado (FlushTraffic). Lo viejo se borra
// aunque el recuento esté apagado.
func (s *Server) RunTraffic(ctx context.Context) {
	flush := time.NewTicker(trafficFlushEvery)
	defer flush.Stop()
	purge := time.NewTicker(trafficPurgeEvery)
	defer purge.Stop()
	run := func(f func(context.Context)) {
		// Sin la cancelación: un volcado a medias ya sacó sus cifras de la memoria.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), trafficTimeout)
		defer cancel()
		f(c)
	}
	run(s.PurgeTraffic)
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush.C:
			run(s.FlushTraffic)
		case <-purge.C:
			run(s.PurgeTraffic)
		}
	}
}

// TrafficVM es el dato de la pantalla «Tráfico».
type TrafficVM struct {
	Page
	trafico.Report
	Off bool
}

// Newest son los días del más reciente al más antiguo.
func (vm TrafficVM) Newest() []trafico.Day {
	out := slices.Clone(vm.Days)
	slices.Reverse(out)
	return out
}

// pageHref es el enlace a una página anotada (una ruta dentro del proyecto).
func (vm TrafficVM) pageHref(name string) string {
	return (&url.URL{Path: vm.Proj.Base() + strings.TrimSuffix(name, "/")}).EscapedPath()
}

func pageLabel(name string) string {
	if name == "/" {
		return "/ (portada)"
	}
	return name
}

func trafficNumber(n int64) string { return strconv.FormatInt(n, 10) }

func (s *Server) projectTraffic(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.can(ctx, u, authz.ProjectSettings, ref) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "trafico", "Tráfico", Crumb{Label: "Tráfico"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rep, err := trafico.Load(ctx, s.q, ref.Project.ID, time.Now())
	if err != nil {
		slog.Error("tráfico: no se pudo leer", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos abrir el tráfico", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	s.render(w, r, http.StatusOK, trafficPage(TrafficVM{Page: pg, Report: rep, Off: s.traffic == nil}))
}
