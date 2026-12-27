package web

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	// La portada no usa el CSS ni el JS de la app, y htmx solo cambia el <body>: desde otra página se abre con una carga normal.
	w.Header().Add("Vary", "HX-Request")
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("HX-Redirect", "/")
		w.WriteHeader(http.StatusOK)
		return
	}
	ctx := r.Context()
	desc := textos.PortadaQueEs.T(ctx) + " " + textos.PortadaOrden.T(ctx)
	vm := vcodigo.PortadaVM{
		Meta: ui.Meta{Title: textos.PortadaTitulo.T(ctx), Description: desc, URL: s.abs("/"), Type: "website",
			Image: s.cardURL("/tarjeta.png", s.siteCardData(ctx)), ImageAlt: "jighub"},
		Signup: s.signupPolicy(r.Context()), CanCreate: s.cfg.ProjectCreation != "admin", Terms: s.terms(), Abuse: s.cfg.AbuseContact != "",
	}
	if vm.Signup != auth.SignupOpen && vm.Signup != auth.SignupClosed {
		vm.Signup = auth.SignupInvite
	}
	if remote := s.jigAccess().Remote; s.cfg.LandingJig && remote != "" {
		st := onboarding.RemoteStepsIn(ctx, s.abs(""), remote, "/mi-organizacion/mi-proyecto", "mi-organizacion.mi-proyecto")
		vm.Jig = append(st[:5:5], st[6]) // instalar, PATH, entrar, traer, carpeta y «land»
		for i, t := range []idioma.Texto{textos.PortadaPasoInstala, textos.PortadaPasoPath, textos.PortadaPasoEntra, textos.PortadaPasoTrae, textos.PortadaPasoCarpeta, textos.PortadaPasoLand} {
			vm.Jig[i].Title = t.T(ctx)
		}
	}
	// Si no se puede saber, la portada sale sin el enlace.
	gq := community.GalleryQuery{Only: []uuid.UUID(nil), Sort: community.SortMoving, Limit: 1, NoArchived: true}
	if _, total, err := s.com.Gallery(r.Context(), gq); err != nil {
		slog.ErrorContext(r.Context(), "portada: proyectos públicos", "error", err)
	} else {
		vm.Projects = total > 0
	}
	s.render(w, r, http.StatusOK, vcodigo.LandingPage(vm))
}
