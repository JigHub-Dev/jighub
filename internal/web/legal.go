package web

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Condiciones de uso, privacidad y contacto de abuso (docs/CUENTAS-Y-PERMISOS.md, «Condiciones y privacidad»).
//
// Sin responsable, dirección y ley aplicable configurados no se enseñan ni se piden: nadie acepta un borrador. Con ellos se
// piden a todas las personas: junto al botón al crear la cuenta y, a quien no las haya aceptado (cuentas anteriores, el primer
// dueño, altas por SSO o SCIM, o una versión nueva), en la siguiente página que abra. Quien cambie qué se guarda cambia el
// texto (legal.templ) y legalVersion.

const legalVersion = "2026-12-22"

// Vías por las que se registra una aceptación.
const (
	viaSignupEmail      = "correo"
	viaSignupProvider   = "proveedor"
	viaSignupInvitation = "invitacion"
	viaNextVisit        = "al-entrar"
)

// LegalVM es una de las páginas legales.
type LegalVM struct {
	Version             string // vacía si no hay condiciones configuradas
	Host                string
	Owner, Address, Law string
	Contact             string // contacto de abuso y de privacidad; vacío si no se configuró
	Back                string // en la página de aceptar, adónde seguir
}

// termsFree son los primeros segmentos que no esperan a que se acepte: lo que usan las máquinas (tokens, jig login, SCIM,
// webhooks), entrar y salir, los ajustes de la cuenta y lo estático. Nadie se queda sin sus tokens ni sin cerrar sesiones.
var termsFree = map[string]bool{
	"legal": true, "salir": true, "ajustes": true, "entrar": true, "registro": true, "recuperar": true, "invitacion": true, "sso": true,
	"oauth": true, "dispositivo": true, "api": true, "mcp": true, "scim": true, "hooks": true,
	"static": true, "assets": true, "img": true, "ayuda": true, "salud": true, "listo": true, "metrics": true,
	"favicon.ico": true, "robots.txt": true, ".well-known": true,
}

func init() {
	reserved["legal"] = true
	rlsNone["legal"] = true
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /legal/{page}", s.legalPage)
		g.HandleFunc("GET /legal/aceptar", s.needUser(s.acceptTermsPage))
		g.HandleFunc("POST /legal/aceptar", s.needUser(s.acceptTermsPost))
	})
}

func (s *Server) termsOn() bool { return s.cfg.LegalConfigured() }

// terms es la versión que hay que aceptar, o vacío si no se pide.
func (s *Server) terms() string {
	if s.termsOn() {
		return legalVersion
	}
	return ""
}

func (s *Server) legalVM() LegalVM {
	return LegalVM{Version: s.terms(), Host: s.shortHost(""), Owner: s.cfg.LegalOwner, Address: s.cfg.LegalAddress, Law: s.cfg.LegalLaw, Contact: s.cfg.AbuseContact}
}

func (s *Server) legalPage(w http.ResponseWriter, r *http.Request) {
	vm := s.legalVM()
	var page templ.Component
	switch name := r.PathValue("page"); {
	case name == "condiciones" && s.termsOn():
		page = termsPage(vm)
	case name == "privacidad" && s.termsOn():
		page = privacyPage(vm)
	case name == "abuso" && vm.Contact != "":
		page = abusePage(vm)
	default:
		s.notFound(w, r)
		return
	}
	s.render(w, r, http.StatusOK, page)
}

// accepted dice si la persona ya aceptó la versión vigente. Si no se puede saber, no se la detiene.
func (s *Server) accepted(r *http.Request, u store.User) bool {
	ok, err := s.q.HasTermsAcceptance(r.Context(), store.HasTermsAcceptanceParams{UserID: u.ID, Version: legalVersion})
	if err != nil {
		slog.ErrorContext(r.Context(), "no se pudo leer la aceptación de las condiciones", "usuario", u.Handle, "error", err)
		return true
	}
	return ok
}

// termsGate lleva a aceptar a quien tiene sesión en el navegador y no aceptó la versión vigente. Solo detiene páginas que se
// abren (GET): lo que ya estaba a medio enviar se envía.
func (s *Server) termsGate(next http.Handler) http.Handler {
	if !s.termsOn() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seg, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		htmx := r.Header.Get("HX-Request") != ""
		if r.Method != http.MethodGet || termsFree[seg] || r.URL.Path == notify.UnsubscribePath || !htmx && !strings.Contains(r.Header.Get("Accept"), "text/html") {
			next.ServeHTTP(w, r)
			return
		}
		u, ok := s.currentUser(r)
		if !ok || u.Kind == "agent" || s.accepted(r, u) {
			next.ServeHTTP(w, r)
			return
		}
		to := "/legal/aceptar?volver=" + url.QueryEscape(r.URL.RequestURI())
		if htmx { // htmx seguiría la redirección y metería la página dentro de la actual
			w.Header().Set("HX-Redirect", to)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	})
}

// afterAccept es adónde seguir: una ruta de esta web o, si no hay una de fiar, el inicio de la persona.
func afterAccept(back string) string {
	if !safeReturn(back) || strings.HasPrefix(back, "/legal/") {
		return "/para-mirar"
	}
	return back
}

func (s *Server) acceptTermsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.termsOn() {
		s.notFound(w, r)
		return
	}
	back := afterAccept(r.URL.Query().Get("volver"))
	if s.accepted(r, u) {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	vm := s.legalVM()
	vm.Back = back
	s.render(w, r, http.StatusOK, acceptPage(vm))
}

func (s *Server) acceptTermsPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.termsOn() {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	if err := s.recordTerms(r, u, viaNextVisit); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar tu aceptación", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	http.Redirect(w, r, afterAccept(r.PostFormValue("volver")), http.StatusSeeOther)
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
	ctx := rls.Maintenance(r.Context(), "espacio personal de una cuenta nueva")
	if err := s.accounts.CreatePersonalSpace(ctx, u, clientIP(r)); err != nil {
		slog.ErrorContext(r.Context(), "no se pudo crear el espacio personal", "usuario", u.Handle, "error", err)
	}
}
