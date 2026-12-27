package web

// «Avisarme» de versiones nuevas y marcadores movidos (internal/relwatch, docs/diseno/AVISOS-DE-VERSION.md).

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/releases"
	"jighub/internal/relwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/avisos-de-version", s.project(s.relWatchPage))
		p.HandleFunc("POST /{org}/{proj}/avisos-de-version", s.project(s.relWatchSave))
		p.HandleFunc("POST /{org}/{proj}/avisos-de-version/marcador", s.project(s.relWatchOne))
	})
}

func (s *Server) relWatches() *relwatch.Service { return relwatch.New(s.pool, s.q, s.jd) }

// releasePublished es lo que pasa al publicar una versión: el webhook y los avisos de quien la esperaba.
func (s *Server) releasePublished(ctx context.Context, p store.Project, rel releases.Release) {
	s.bridge.ReleasePublished(ctx, p, rel)
	s.fixReleasedNotice(context.WithoutCancel(ctx), p, rel)
	if err := s.relWatches().ReleasePublished(context.WithoutCancel(ctx), p, rel.Tag, rel.CreatedBy); err != nil {
		slog.WarnContext(ctx, "avisos de versión: no se pudo avisar", "proyecto", p.ID, "versión", rel.Tag, "error", err)
	}
}

// relWatchGate: hace falta una persona; leer el proyecto ya lo comprobó s.project.
func (s *Server) relWatchGate(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	if u == nil {
		s.toLogin(w, r)
		return false
	}
	if u.Kind == "agent" {
		s.fail(w, r, http.StatusForbidden, textos.CuentasDatosAvisosDePersonas.T(r.Context()), textos.CuentasDatosAgentePorAPI.T(r.Context()))
		return false
	}
	return true
}

func (s *Server) relWatchPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	ctx := r.Context()
	svc := s.relWatches()
	releasesOn, watched, err := svc.Get(ctx, ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CuentasDatosNoLeerAvisos.T(ctx), textos.CuentasDatosRecargaSegundos.T(ctx))
		return
	}
	_, now, err := svc.Current(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcuentas.RelWatchVM{Base: ref.Base() + "/avisos-de-version", Releases: releasesOn,
		Page: s.lite(w, r, ref, u, "versiones", textos.CuentasDatosAvisarme.T(ctx), vbase.Crumb{Label: textos.CuentasDatosVersiones.T(ctx), Href: ref.Base() + "/versiones"}, vbase.Crumb{Label: textos.CuentasDatosAvisarme.T(ctx)})}
	names := make([]string, 0, len(now))
	for name := range now {
		names = append(names, name)
	}
	for name := range watched {
		if _, listed := now[name]; !listed {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		vm.Markers = append(vm.Markers, vcuentas.RelWatchMarker{Name: name, Tx: "@" + strconv.FormatUint(now[name], 10), On: watched[name],
			Pattern: relwatch.IsPattern(name)})
	}
	s.render(w, r, http.StatusOK, vcuentas.RelWatchView(vm))
}

func (s *Server) relWatchSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.CuentasDatosNoEntendimosForm.T(r.Context()), textos.CuentasDatosRecargaYReintenta.T(r.Context()))
		return
	}
	picked := r.PostForm["marcador"]
	if pattern := strings.TrimPrefix(strings.TrimSpace(r.PostForm.Get("patron")), "@"); pattern != "" {
		if !relwatch.ValidPattern(pattern) {
			s.fail(w, r, http.StatusUnprocessableEntity, textos.CuentasDatosPatronNoVale.T(r.Context()), textos.CuentasDatosPatronDetalle.T(r.Context()))
			return
		}
		picked = append(picked, pattern)
	}
	if s.relWatchStore(w, r, ref, u, r.PostForm.Get("versiones") != "", picked) {
		s.avisoSet(w, "ok", textos.CuentasDatosGuardado.T(r.Context()))
		http.Redirect(w, r, ref.Base()+"/avisos-de-version", http.StatusSeeOther)
	}
}

// relWatchStore deja vigilado lo pedido; los nombres que no son un marcador móvil ni un patrón se ignoran. false: ya respondió.
func (s *Server) relWatchStore(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, versions bool, names []string) bool {
	ctx := r.Context()
	svc := s.relWatches()
	var all, movable map[string]uint64
	var watched map[string]bool
	if len(names) > 0 {
		var err error
		if _, watched, err = svc.Get(ctx, ref.Project.ID, u.ID); err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusServiceUnavailable, textos.CuentasDatosNoSeGuardo.T(ctx), textos.CuentasDatosReintentaSegundos.T(ctx))
			return false
		}
		if all, movable, err = svc.Current(ctx, ref.Project); err != nil {
			s.jigdFail(w, r, err)
			return false
		}
	}
	want, _ := relwatch.Want(names, movable, watched)
	err := svc.Set(ctx, ref.Project.ID, u.ID, versions, want)
	switch {
	case errors.Is(err, relwatch.ErrLimit):
		s.fail(w, r, http.StatusTooManyRequests, textos.CuentasDatosNoSePuede.T(ctx), idioma.Mensaje(ctx, err))
		return false
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CuentasDatosNoSeGuardo.T(ctx), textos.CuentasDatosReintentaSegundos.T(ctx))
		return false
	}
	if len(names) > 0 {
		if err := svc.Prime(ctx, ref.Project.ID, u.ID, all); err != nil { // lo hará la siguiente pasada
			s.logErr(r, err)
		}
	}
	return true
}

// relWatchOne sigue o deja de seguir un marcador desde la lista de marcadores, sin tocar lo demás que se vigila.
func (s *Server) relWatchOne(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.CuentasDatosNoEntendimosForm.T(r.Context()), textos.CuentasDatosRecargaYReintenta.T(r.Context()))
		return
	}
	versions, watched, err := s.relWatches().Get(r.Context(), ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CuentasDatosNoSeGuardo.T(r.Context()), textos.CuentasDatosReintentaSegundos.T(r.Context()))
		return
	}
	name, follow := r.PostForm.Get("nombre"), r.PostForm.Get("seguir") == "1"
	if follow {
		watched[name] = true
	} else {
		delete(watched, name)
	}
	if !s.relWatchStore(w, r, ref, u, versions, slices.Sorted(maps.Keys(watched))) {
		return
	}
	said := textos.CuentasDatosSiguesMarcador.T(r.Context(), name)
	if !follow {
		said = textos.CuentasDatosDejasteDeSeguirMarc.T(r.Context(), name)
	}
	s.avisoSet(w, "ok", said)
	http.Redirect(w, r, ref.Base()+"/troncos", http.StatusSeeOther)
}
