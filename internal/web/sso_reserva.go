package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"

	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// Lo que se ve sin haber entrado (docs/DECISIONES.md, 2026-12-21). Las direcciones /sso/{ref}/… llevan el identificador opaco de la
// organización (sso_ref), nunca su nombre: quien busca por el dominio de su correo llega al proveedor sin que jighub la nombre. Las
// rutas de una organización privada responden a quien no puede saber de ella lo mismo que a un identificador inventado. Se le abren
// a: una sesión que la ve y quien trae la clave de su dirección de entrada (la que sus dueños copian en Seguridad y reparten a su
// equipo o ponen en el proveedor; la pueden cambiar). Además, quien ya empezó la entrada (su ceremonia) y la respuesta firmada del
// proveedor SAML.

// ssoEntryKey es la clave de la dirección de entrada de una organización: un HMAC de su identificador y de la generación de la
// clave, sin secreto que guardar.
func (s *Server) ssoEntryKey(org store.Organization) string { return ssoEntryKeyWith(s.ssoKey, org) }

func ssoEntryKeyWith(key []byte, org store.Organization) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "jighub sso entrada:%s:%d", org.ID, org.SsoKeyGen)
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// ssoExposed dice si a esta petición se le abren las rutas de entrada de la organización.
func (s *Server) ssoExposed(r *http.Request, org store.Organization) bool {
	if !org.Private {
		return true
	}
	if key := r.URL.Query().Get("clave"); key != "" {
		// Mientras se rota la clave de la instalación, la dirección repartida antes sigue abriendo.
		for _, master := range secretbox.Claves(s.ssoKey) {
			if hmac.Equal([]byte(key), []byte(ssoEntryKeyWith(master, org))) {
				return true
			}
		}
	}
	u, ok := s.currentUser(r)
	return ok && s.ssoKnows(r.Context(), org, u)
}

// ssoKnows dice si esa persona ya puede saber de la organización. Pertenecer basta aunque exija SSO y esta sesión todavía no lo
// sea: es justo lo que viene a hacer.
func (s *Server) ssoKnows(ctx context.Context, org store.Organization, u store.User) bool {
	if _, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID}); err == nil {
		return true
	}
	return s.orgShown(ctx, org, &u)
}

// ssoLookup carga la organización y su conexión de la ruta, sin responder nada.
func (s *Server) ssoLookup(r *http.Request) (store.Organization, store.SsoConnection, bool) {
	ref := r.PathValue("ref")
	if !isSSORef(ref) {
		return store.Organization{}, store.SsoConnection{}, false
	}
	org, err := s.q.GetOrgBySSORef(r.Context(), ref)
	if err != nil {
		return store.Organization{}, store.SsoConnection{}, false
	}
	conn, err := s.q.GetSSOConnectionOfOrg(r.Context(), org.ID)
	if err != nil {
		return store.Organization{}, store.SsoConnection{}, false
	}
	return org, conn, true
}

// ssoEntry es ssoLookup para las rutas de entrada: inexistente, sin SSO y privada que no se abre a esta petición dan el mismo 404.
func (s *Server) ssoEntry(w http.ResponseWriter, r *http.Request) (store.Organization, store.SsoConnection, bool) {
	org, conn, ok := s.ssoLookup(r)
	if !ok || !s.ssoExposed(r, org) {
		s.notFound(w, r)
		return store.Organization{}, store.SsoConnection{}, false
	}
	return org, conn, true
}
