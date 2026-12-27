package web

import (
	"log/slog"
	"net/http"

	"github.com/a-h/templ"

	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcomunidad"
)

// Condiciones de uso, privacidad y contacto de abuso (docs/CUENTAS-Y-PERMISOS.md, «Condiciones y privacidad»).
//
// Sin responsable, dirección y ley aplicable configurados no se enseñan: nadie acepta un borrador. Con ellos, la frase junto al
// botón de crear la cuenta es la aceptación y de ella queda constancia. Nunca hay una pantalla aparte para aceptar. Quien
// cambie qué se guarda cambia el texto (legal.templ) y legalVersion.

const legalVersion = "2026-12-22"

// Vías por las que se registra una aceptación.
const (
	viaSignupEmail      = "correo"
	viaSignupProvider   = "proveedor"
	viaSignupInvitation = "invitacion"
	viaOwnSpace         = "espacio" // al crear el espacio personal de una cuenta que no pasó por el alta
)

func init() {
	reserved["legal"] = true
	rlsNone["legal"] = true
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /legal/{page}", s.legalPage)
	})
}

func (s *Server) termsOn() bool { return s.cfg.LegalConfigured() }

// terms es la versión vigente, o vacío si no hay condiciones.
func (s *Server) terms() string {
	if s.termsOn() {
		return legalVersion
	}
	return ""
}

func (s *Server) legalVM() vcomunidad.LegalVM {
	return vcomunidad.LegalVM{Version: s.terms(), Host: s.shortHost(""), Owner: s.cfg.LegalOwner, Address: s.cfg.LegalAddress, Law: s.cfg.LegalLaw, Contact: s.cfg.AbuseContact, Traffic: s.cfg.Traffic}
}

func (s *Server) legalPage(w http.ResponseWriter, r *http.Request) {
	vm := s.legalVM()
	var page templ.Component
	switch name := r.PathValue("page"); {
	case name == "condiciones" && s.termsOn():
		page = vcomunidad.TermsPage(vm)
	case name == "privacidad" && s.termsOn():
		page = vcomunidad.PrivacyPage(vm)
	case name == "abuso" && vm.Contact != "":
		page = vcomunidad.AbusePage(vm)
	default:
		s.notFound(w, r)
		return
	}
	s.render(w, r, http.StatusOK, page)
}

func (s *Server) recordTerms(r *http.Request, u store.User, via string) error {
	return s.q.AddTermsAcceptance(r.Context(), store.AddTermsAcceptanceParams{UserID: u.ID, Version: legalVersion, Via: via, Ip: clientIP(r)})
}

// newAccount es lo que sigue a toda alta hecha por la propia persona: deja constancia de lo que aceptó (la frase junto al
// botón, ver termsNote) y crea su espacio personal. La cuenta ya existe: si algo falla queda en el registro.
func (s *Server) newAccount(r *http.Request, u store.User, via string) {
	if s.termsOn() {
		if err := s.recordTerms(r, u, via); err != nil {
			slog.ErrorContext(r.Context(), "no se pudo registrar la aceptación de las condiciones", "usuario", u.Handle, "error", err)
		}
	}
	if err := s.q.SetUserLanguage(r.Context(), store.SetUserLanguageParams{ID: u.ID, Language: string(idioma.Actual(r.Context()))}); err != nil {
		slog.ErrorContext(r.Context(), "idioma de la cuenta nueva", "usuario", u.Handle, "error", err)
	}
	ctx := rls.Maintenance(r.Context(), "espacio personal de una cuenta nueva") // idioma: no
	if err := s.accounts.CreatePersonalSpace(ctx, u, clientIP(r)); err != nil {
		slog.ErrorContext(r.Context(), "no se pudo crear el espacio personal", "usuario", u.Handle, "error", err)
	}
}
