package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Una sesión que nace del SSO de una organización vale solo para ella (docs/CUENTAS-Y-PERMISOS.md, «Hasta dónde llega una
// sesión de SSO»). Aquí se decide, una vez por petición, si la petición es de esa organización: fuera de ella no hay sesión
// (auth.UserFor no la devuelve), y dentro authz recorta a ella. Una ruta nueva nace cerrada: solo se abre lo de abajo. La
// instalación de una sola empresa es la excepción (jighub_sso_whole_account).

// ssoOwnPath dice si la ruta es de la organización (slug y la referencia de su SSO): sus proyectos y tableros, su
// administración, su propio SSO, salir, aceptar las condiciones, «confirma que eres tú», que solo confirma esta misma
// sesión, y /ajustes/sesion, que solo dice si sigue abierta (conserva.js la pregunta antes de enviar). Lo de la persona que
// cuelga de /orgs/{org} (seguirla, enseñarla en el perfil, patrocinarla, contestar a una invitación, a que la nombren dueña o a
// una petición de traspaso) no entra.
func ssoOwnPath(path, slug, ref string) bool {
	seg := strings.Split(strings.TrimPrefix(path, "/"), "/")
	switch {
	case path == "/salir" || path == "/ajustes/sesion" || path == vbase.ConfirmPath || strings.HasPrefix(path, vbase.ConfirmPath+"/"):
		return true
	case seg[0] == "sso":
		return len(seg) >= 3 && ref != "" && seg[1] == ref
	case seg[0] == "orgs":
		return len(seg) >= 2 && seg[1] == slug && (len(seg) == 2 || !slices.Contains([]string{"en-mi-perfil", "seguir", "patrocinar", "ser-duena", "responder-invitacion", "peticiones-de-traspaso"}, seg[2]))
	}
	return seg[0] == slug && !reserved[seg[0]]
}

// ssoEnrolPath son las rutas con las que se activa el TOTP, nada de lo que lo cambia después.
func ssoEnrolPath(path string) bool {
	switch path {
	case "/ajustes/dos-pasos", "/ajustes/dos-pasos/iniciar", "/ajustes/dos-pasos/confirmar", "/ajustes/dos-pasos/cancelar":
		return true
	}
	return false
}

// ssoOnlyWayIn dice si la organización exige dos pasos y a la cuenta solo la abre su SSO: no tiene una sesión entera desde
// la que activarlos, así que se le deja activar el TOTP desde esta. El TOTP solo no abre ninguna sesión; una passkey sí, y
// por eso no se registra desde aquí.
func (s *Server) ssoOnlyWayIn(ctx context.Context, user, org uuid.UUID) bool {
	ok, err := s.q.SSOOnlyWayIn(rls.Maintenance(ctx, "¿a la cuenta solo la abre este SSO?"), store.SSOOnlyWayInParams{OrgID: org, UserID: user})
	if err != nil {
		slog.ErrorContext(ctx, "sso: no se pudo saber cómo entra la cuenta", "error", err)
		return false
	}
	return ok
}

// ssoSession lee a qué organización se ciñe una sesión nacida de un SSO; pgx.ErrNoRows si no lo es. Open queda para quien
// llama, salvo la que abre la cuenta entera.
func (s *Server) ssoSession(ctx context.Context, hash []byte) (store.GetSessionSSOScopeRow, authz.SSOSession, error) {
	row, err := s.q.GetSessionSSOScope(rls.Maintenance(ctx, "a qué organización se ciñe la sesión"), hash)
	if err != nil {
		return row, authz.SSOSession{}, err
	}
	whole := row.WholeAccount && s.cfg.Mode != config.ModeCloud
	return row, authz.SSOSession{UserID: row.UserID, OrgID: row.OrgID, Open: whole, Narrow: !whole}, nil
}

// ssoScoped va antes de todo lo que pregunta quién es la persona. Si no puede leer el alcance no hace nada: sin él,
// UserFor no da por abierta una sesión de SSO.
func (s *Server) ssoScoped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok := sessionToken(r); tok != "" && !strings.HasPrefix(r.URL.Path, "/static/") {
			row, ss, err := s.ssoSession(r.Context(), auth.SessionHash(tok))
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				slog.ErrorContext(r.Context(), "sso: no se pudo leer el alcance de la sesión", "error", err)
			default:
				ss.Open = ss.Open || ssoOwnPath(r.URL.Path, row.Slug, row.SsoRef)
				if !ss.Open && ssoEnrolPath(r.URL.Path) {
					ss.Open = s.ssoOnlyWayIn(r.Context(), row.UserID, row.OrgID)
				}
				if !ss.Open {
					ss.Open = s.ssoInvitation(r, row.UserID, row.OrgID)
				}
				// La portada y «Proyectos» (adonde llevan el logo y el final del segundo paso) son, para esta sesión, los de su
				// organización: mandarla a /entrar sería echarla.
				if !ss.Open && r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/proyectos") {
					http.Redirect(w, r, "/orgs/"+vbase.Escape(row.Slug)+"/proyectos", http.StatusSeeOther)
					return
				}
				r = r.WithContext(authz.WithSSOSession(r.Context(), ss))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ssoInvitation dice si la petición es de un enlace de invitación de la organización de la sesión: es la única forma de que
// quien tiene que entrar con su SSO pueda aceptarlo. Los de otra organización quedan fuera.
func (s *Server) ssoInvitation(r *http.Request, user, org uuid.UUID) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/invitacion/")
	if !ok {
		return false
	}
	token, _, _ := strings.Cut(rest, "/")
	link, err := s.accounts.LookupInvitation(rls.Maintenance(r.Context(), "de qué organización es el enlace de invitación"), token, user)
	return err == nil && link.Org.ID == org
}

// ssoOutsideNotice explica por qué se pide entrar a quien ya entró con SSO y abre algo de fuera de su organización.
func (s *Server) ssoOutsideNotice(w http.ResponseWriter, r *http.Request) {
	ss, ok := authz.SSOSessionFrom(r.Context())
	if !ok || ss.Open || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return
	}
	s.avisoSet(w, "aviso", "Entraste con el inicio de sesión único de una organización y esa sesión solo abre lo suyo. Para el resto de tu cuenta, entra con tu passkey, GitHub, Google o «No puedo entrar», si tu cuenta los tiene.")
}
