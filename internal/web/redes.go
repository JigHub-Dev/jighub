package web

// Redes de una organización (docs/diseno/redes-de-organizacion.md): la pestaña «Redes», la salida de la administración de la
// instalación, lo que ve quien está fuera y la anotación de los rechazos. El recorte está en authz/redes.go.

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/redes", s.acct(s.orgNetworks))
		g.HandleFunc("POST /orgs/{org}/redes", s.acct(s.fresh(s.orgNetworksSave)))
		g.HandleFunc("POST /admin/organizaciones/{org}/redes/quitar", s.adminOnly(s.fresh(s.adminNetworksRemove)))
	})
	auditLabels[audit.OrgNetworksChanged] = "Cambió las redes permitidas de la organización"
	auditLabels[audit.OrgNetworksRemovedByAdmin] = "Quitó el límite de redes desde la administración"
	auditLabels[audit.OrgNetworksRejected] = "Intento desde fuera de las redes permitidas"
}

// OrgNetworksVM es la pestaña «Redes».
type OrgNetworksVM struct {
	OrgVM
	Text  string // los rangos guardados, uno por línea
	Count int
	Addr  string // la dirección de quien mira
}

func (s *Server) loadOrgNetworks(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, false
	}
	return org, true
}

func (s *Server) orgNetworks(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgNetworks(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	list, err := accounts.NetworksOfOrg(ctx, s.q, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las redes", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "redes", "Redes")
	s.render(w, r, http.StatusOK, orgNetworksPage(OrgNetworksVM{OrgVM: base, Text: strings.Join(list, "\n"), Count: len(list), Addr: authz.ParseClientAddr(clientIP(r)).String()}))
}

func (s *Server) orgNetworksSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgNetworks(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	text := r.PostFormValue("redes")
	msg := "Redes guardadas. Desde fuera de ellas solo se ve lo público de la organización."
	if strings.TrimSpace(text) == "" {
		msg = "Sin límite de redes: se entra desde cualquier dirección."
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/redes", s.accounts.SetOrgNetworks(r.Context(), c, org, text), msg)
}

func (s *Server) adminNetworksRemove(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, err := s.accounts.RemoveOrgNetworks(r.Context(), c, r.PathValue("org"))
	if org.Slug == "" {
		s.adminFail(w, r, err)
		return
	}
	s.finish(w, r, "/admin/organizaciones/"+org.Slug, err, "Quitaste el límite de redes de "+org.Name+". Sus dueños pueden volver a ponerlo.")
}

// networkWall explica, en vez de un «no existe», que a esa cuenta la deja fuera la red. Solo a quien authz recortó en la
// organización de la dirección que pidió, o sea, a quien tiene con qué entrar en ella.
func (s *Server) networkWall(w http.ResponseWriter, r *http.Request) bool {
	rejected := authz.Rejections(r.Context())
	if len(rejected) == 0 {
		return false
	}
	slug, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if slug == "orgs" {
		slug, _, _ = strings.Cut(rest, "/")
	}
	org, err := s.q.GetOrgBySlug(r.Context(), slug)
	if err != nil || !slices.ContainsFunc(rejected, func(x authz.Rejection) bool { return x.Org == org.ID }) {
		return false
	}
	noStore(w)
	s.fail(w, r, http.StatusForbidden, "Desde esta red no se entra", org.Name+" solo admite el acceso desde sus redes, y tu dirección, "+
		authz.ParseClientAddr(clientIP(r)).String()+", no está en ellas. Conéctate desde una (por ejemplo, con la VPN de la empresa) o pide a quien dirige la organización que la añada. Lo público se sigue viendo sin iniciar sesión.")
	return true
}

// auditNetworkRejections anota lo que la petición se encontró cerrado por red. Se llama al acabar, sin transacción abierta.
func (s *Server) auditNetworkRejections(ctx context.Context, ip string) {
	for _, x := range authz.Rejections(ctx) {
		org, err := s.q.GetOrg(ctx, x.Org)
		if err != nil {
			continue
		}
		s.audit.Log(rls.WithOrg(context.WithoutCancel(ctx), org.ID), audit.Event{OrgID: &org.ID, ActorID: x.Account, ActorKind: x.Kind, TokenID: x.TokenID,
			Action: audit.OrgNetworksRejected, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: ip})
	}
}
