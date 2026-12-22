package web

// «Avisarme» de versiones nuevas y marcadores movidos (internal/relwatch, docs/diseno/AVISOS-DE-VERSION.md).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"jighub/internal/releases"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/avisos-de-version", s.project(s.relWatchPage))
		p.HandleFunc("POST /{org}/{proj}/avisos-de-version", s.project(s.relWatchSave))
	})
}

func (s *Server) relWatches() *relwatch.Service { return relwatch.New(s.pool, s.q, s.jd) }

// releasePublished es lo que pasa al publicar una versión: el webhook y los avisos de quien la esperaba.
func (s *Server) releasePublished(ctx context.Context, p store.Project, rel releases.Release) {
	s.bridge.ReleasePublished(ctx, p, rel)
	if err := s.relWatches().ReleasePublished(context.WithoutCancel(ctx), p, rel.Tag, rel.CreatedBy); err != nil {
		slog.WarnContext(ctx, "avisos de versión: no se pudo avisar", "proyecto", p.ID, "versión", rel.Tag, "error", err)
	}
}

type relWatchMarker struct {
	Name, Tx string
	On       bool
}

type relWatchVM struct {
	Page
	Base     string
	Releases bool
	Markers  []relWatchMarker
}

// relWatchGate: hace falta una persona; leer el proyecto ya lo comprobó s.project.
func (s *Server) relWatchGate(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, "Los avisos son de personas", "Un agente recibe lo suyo por la API.")
		return false
	}
	return true
}

func (s *Server) relWatchPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	ctx := r.Context()
	svc := s.relWatches()
	releasesOn, watched, err := svc.Get(ctx, ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer tus avisos", "Vuelve a cargar en unos segundos.")
		return
	}
	now, err := svc.Movable(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := relWatchVM{Base: ref.Base() + "/avisos-de-version", Releases: releasesOn,
		Page: s.lite(w, r, ref, u, "versiones", "Avisarme", Crumb{Label: "Versiones", Href: ref.Base() + "/versiones"}, Crumb{Label: "Avisarme"})}
	names := make([]string, 0, len(now))
	for name := range now {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		vm.Markers = append(vm.Markers, relWatchMarker{Name: name, Tx: "@" + strconv.FormatUint(now[name], 10), On: watched[name]})
	}
	s.render(w, r, http.StatusOK, relWatchView(vm))
}

func (s *Server) relWatchSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	ctx := r.Context()
	svc := s.relWatches()
	want := map[string]uint64{}
	if picked := r.PostForm["marcador"]; len(picked) > 0 {
		now, err := svc.Movable(ctx, ref.Project)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		for _, name := range picked {
			if tx, ok := now[name]; ok { // solo marcadores que existen y se mueven
				want[name] = tx
			}
		}
	}
	err := svc.Set(ctx, ref.Project.ID, u.ID, r.PostForm.Get("versiones") != "", want)
	switch {
	case errors.Is(err, relwatch.ErrLimit):
		s.fail(w, r, http.StatusTooManyRequests, "No se puede", err.Error())
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo guardar", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.avisoSet(w, "ok", "Guardado.")
	http.Redirect(w, r, ref.Base()+"/avisos-de-version", http.StatusSeeOther)
}
