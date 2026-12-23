package web

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/community"
	"jighub/internal/onboarding"
	"jighub/internal/web/ui"
)

// PortadaVM es la portada de la nube para quien llega sin sesión: solo ofrece lo que esta instalación hace hoy.
type PortadaVM struct {
	Meta      ui.Meta
	Signup    string            // auth.SignupOpen, SignupInvite o SignupClosed
	Jig       []onboarding.Step // órdenes para usar jig desde la propia máquina; vacío si hoy no funcionan aquí
	CanCreate bool              // cualquiera con cuenta puede abrir proyectos
	Projects  bool              // hay proyectos públicos que explorar
	Terms     string
	Abuse     bool
}

// Los textos de la portada que también salen en sus metadatos y en la tarjeta para compartir (siteCard).
const (
	portadaTitular = "Muchos programan a la vez. El código sigue siendo uno."
	portadaQueEs   = "En jighub, personas y agentes de IA cambian el mismo código al mismo tiempo sin pisarse."
	portadaOrden   = "Cada cambio entra en orden, con su número, su autor y su motivo."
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
	const desc = portadaQueEs + " " + portadaOrden
	vm := PortadaVM{
		Meta: ui.Meta{Title: "jighub: muchos programan a la vez, el código sigue siendo uno", Description: desc, URL: s.abs("/"), Type: "website",
			Image: s.abs("/tarjeta.png"), ImageAlt: "jighub"},
		Signup: s.signupPolicy(r.Context()), CanCreate: s.cfg.ProjectCreation != "admin", Terms: s.terms(), Abuse: s.cfg.AbuseContact != "",
	}
	if vm.Signup != auth.SignupOpen && vm.Signup != auth.SignupClosed {
		vm.Signup = auth.SignupInvite
	}
	if remote := s.jigAccess().remote; s.cfg.LandingJig && remote != "" {
		st := onboarding.RemoteSteps(s.abs(""), remote, "/mi-organizacion/mi-proyecto", "mi-organizacion.mi-proyecto")
		vm.Jig = append(st[:5:5], st[6]) // instalar, PATH, entrar, traer, carpeta y «land»
	}
	// Si no se puede saber, la portada sale sin el enlace.
	gq := community.GalleryQuery{Only: []uuid.UUID(nil), Sort: community.SortMoving, Limit: 1}
	if _, total, err := s.com.Gallery(r.Context(), gq); err != nil {
		slog.ErrorContext(r.Context(), "portada: proyectos públicos", "error", err)
	} else {
		vm.Projects = total > 0
	}
	s.render(w, r, http.StatusOK, landingPage(vm))
}
