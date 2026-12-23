package web

// «Duración máxima de la sesión» y «avisos por correo solo a tus dominios», en la pestaña Seguridad
// (internal/accounts/sesion_y_correo.go), y el muro de quien abre la organización con una sesión pasada.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/seguridad/sesion", s.acct(s.fresh(s.sessionLimitSave)))
		g.HandleFunc("POST /orgs/{org}/seguridad/correo-dominio", s.acct(s.fresh(s.mailDomainSave)))
	})
	auditLabels[audit.OrgSessionLimitSet] = "Limitó la duración de la sesión"
	auditLabels[audit.OrgSessionLimitOff] = "Quitó el límite de duración de la sesión"
	auditLabels[audit.OrgMailDomainOn] = "Limitó los avisos por correo a sus dominios verificados"
	auditLabels[audit.OrgMailDomainOff] = "Dejó de limitar los avisos por correo por dominio"
}

func (s *Server) sessionLimitSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	hours := 0
	if raw := formVal(r, "horas"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			n = -1 // lo rechaza el servicio con el rango
		}
		hours = n
	}
	msg := "Ya no hay límite de duración de la sesión."
	if hours > 0 {
		msg = "Desde ahora, para abrir lo de la organización hay que haber confirmado quién eres en las últimas " + strconv.Itoa(hours) + " horas."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad", s.accounts.SetSessionMaxHours(r.Context(), c, org, hours), msg)
}

func (s *Server) mailDomainSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "exigir") == "si"
	msg := "Los avisos ya salen a cualquier dirección."
	if on {
		msg = "Desde ahora los avisos por correo de la organización solo salen a tus dominios verificados."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad", s.accounts.SetMailVerifiedDomainsOnly(r.Context(), c, org, on), msg)
}

func sessionHoursValue(h int32) string {
	if h <= 0 {
		return ""
	}
	return strconv.Itoa(int(h))
}

// SessionAgeWallVM es lo que ve quien abre una organización con una sesión más vieja de lo que admite.
type SessionAgeWallVM struct {
	Page
	Org store.Organization
	// Confirm lleva a «Confirma que eres tú» y vuelve; vacío si la cuenta no tiene con qué confirmar.
	Confirm    string
	CanTurnOff bool
}

// sessionAgeWall corta la petición si la sesión supera lo que la organización admite. La decisión vive en authz
// (SessionTooOld) y también frena las rutas que pasan por Decide.
func (s *Server) sessionAgeWall(w http.ResponseWriter, r *http.Request, org store.Organization, actor authz.Actor) bool {
	if actor.IsAnonymous() || org.SessionMaxHours == 0 {
		return false
	}
	blocked, err := s.authz.SessionTooOld(r.Context(), actor, org.ID)
	if err != nil {
		return s.failClosed(w, r, err)
	}
	if !blocked {
		return false
	}
	u, _ := s.currentUser(r)
	required, err := s.auth.RequiredProof(r.Context(), u.ID)
	if err != nil {
		return s.failClosed(w, r, err)
	}
	vm := SessionAgeWallVM{Page: Page{Title: "Confirma que eres tú", User: &u, Crumbs: []Crumb{{Label: org.Name}}}, Org: org,
		CanTurnOff: s.authz.Can(r.Context(), actor, authz.OrgSecurity, authz.OrgRes(org.ID))}
	if required != auth.ProofNone {
		back := r.URL.RequestURI()
		if r.Method != http.MethodGet {
			back = s.refererPath(r, "/orgs/"+escape(org.Slug))
		}
		vm.Confirm = confirmURL(back)
	}
	noStore(w)
	setNotice(w, r, "Esta organización pide que confirmes quién eres. Hazlo en otra pestaña y vuelve a enviar.")
	s.render(w, r, http.StatusForbidden, sessionAgeWallPage(vm))
	return true
}
