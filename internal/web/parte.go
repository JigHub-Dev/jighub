package web

// «Mientras no mirabas»: el parte del enjambre de un proyecto ({proyecto}/enjambre/parte). Lo arma internal/parte, lo mismo que la
// API (docs/diseno/PARTE-DEL-ENJAMBRE.md).

import (
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/parte"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/enjambre/parte", s.project(s.swarmReportOne))
		p.HandleFunc("GET /{org}/{proj}/enjambre/parte/markdown", s.project(s.swarmReportOneDownload))
		p.HandleFunc("POST /{org}/{proj}/enjambre/parte/visto", s.project(s.swarmReportOneSeen))
	})
}

func (s *Server) swarmReportSources() parte.Sources {
	return parte.Sources{Sources: s.swarmVistaSources()}
}

// swarmReportActor es quien pide el parte: el del token si la petición vino con uno.
func swarmReportActor(r *http.Request, u store.User) authz.Actor {
	if actor, token := ctxActor(r.Context()); token {
		return actor
	}
	return actorOf(&u)
}

// swarmReportPeriod lee `desde` y `horas` con la marca de lo visto. Mal pedidos, vale el periodo de siempre y vm lo dice.
func (s *Server) swarmReportPeriod(r *http.Request, user uuid.UUID, project *uuid.UUID, vm *vbase.SwarmReportVM) (parte.Period, error) {
	seen, err := parte.Seen(r.Context(), s.q, user, project)
	if err != nil {
		return parte.Period{}, err
	}
	q := r.URL.Query()
	vm.Since, vm.Hours = q.Get("desde"), q.Get("horas")
	now := time.Now()
	per, err := parte.Parse(vm.Since, vm.Hours, seen, now)
	if err != nil {
		vm.Error = textos.EnjambrePartePeriodoNoVale.T(r.Context())
		return parte.Parse("", "", seen, now)
	}
	return per, nil
}

func (s *Server) swarmReportBroken(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "parte del enjambre", "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoArmamos.T(r.Context()), textos.EnjambreParteFalloLectura.T(r.Context()))
}

// swarmReportLoadOne arma el de un proyecto, que es de sus miembros.
func (s *Server) swarmReportLoadOne(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vbase.SwarmReportVM, bool) {
	vm := vbase.SwarmReportVM{Base: ref.Base() + "/enjambre/parte"}
	if u == nil {
		s.toLogin(w, r)
		return vm, false
	}
	per, err := s.swarmReportPeriod(r, u.ID, &ref.Project.ID, &vm)
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	rep, member, err := s.swarmReportSources().One(r.Context(), swarmReportActor(r, *u), ref.Project, per)
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	if !member {
		s.fail(w, r, http.StatusForbidden, textos.EnjambreParteDeMiembros.T(r.Context()), textos.EnjambreParteLoVenMiembros.T(r.Context()))
		return vm, false
	}
	vm.R = rep
	return vm, true
}

func (s *Server) swarmReportOne(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, good := s.swarmReportLoadOne(w, r, ref, u)
	if !good {
		return
	}
	page, err := s.dbPage(r.Context(), ref, u, "enjambre", textos.EnjambreParteMientras.T(r.Context()), vbase.Crumb{Label: textos.BarraEnjambre.T(r.Context()), Href: ref.Base() + "/enjambre"}, vbase.Crumb{Label: textos.EnjambreParteMientras.T(r.Context())})
	if err != nil {
		s.swarmReportBroken(w, r, err)
		return
	}
	vm.Page = page
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vbase.SwarmReportPage(vm))
}

func (s *Server) swarmReportOneDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if vm, good := s.swarmReportLoadOne(w, r, ref, u); good {
		name := textos.EnjambreParteMientrasDe.T(r.Context(), ref.Org.Slug+"/"+ref.Project.Slug)
		s.swarmReportSend(w, parte.FileName(ref.Project.Slug, vm.R.Period), vm.R.Markdown(r.Context(), name, strings.TrimRight(s.cfg.BaseURL, "/"), time.Now()))
	}
}

func (s *Server) swarmReportSend(w http.ResponseWriter, name, body string) {
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(body))
}

// swarmReportMark anota hasta dónde miró u (el `hasta` del parte que tenía delante) y vuelve a la pantalla.
func (s *Server) swarmReportMark(w http.ResponseWriter, r *http.Request, u store.User, project *uuid.UUID, back string) {
	at, err := time.Parse(time.RFC3339, r.PostFormValue("hasta"))
	if err != nil {
		at = time.Now()
	}
	err = parte.MarkSeen(r.Context(), s.q, u.ID, project, at)
	s.finish(w, r, back, err, textos.EnjambreParteMarcadoVisto.T(r.Context()))
}

func (s *Server) swarmReportOneSeen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.isMember(r.Context(), ref.Project, u) {
		s.fail(w, r, http.StatusForbidden, textos.EnjambreParteDeMiembros.T(r.Context()), textos.EnjambreParteLoVenMiembros.T(r.Context()))
		return
	}
	s.swarmReportMark(w, r, *u, &ref.Project.ID, ref.Base()+"/enjambre/parte")
}
