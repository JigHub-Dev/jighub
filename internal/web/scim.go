package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/scim"
	"jighub/internal/store"
)

// Aprovisionamiento SCIM 2.0 por organización. El servidor SCIM (/scim/v2/{org}/) vive en internal/scim y solo acepta el token
// SCIM de esa organización; esta pantalla (Organización → Seguridad → Aprovisionamiento SCIM) crea y revoca esos tokens.
// Las mutaciones están en internal/accounts (scim*.go).

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		// Sin sesión ni comprobación de origen (sameOrigin): se autentica solo con el token SCIM de la petición.
		g.Handle("/scim/v2/", scim.New(s.accounts, s.cfg.BaseURL))
		g.HandleFunc("GET /orgs/{org}/seguridad/scim", s.acct(s.orgScim))
		g.HandleFunc("POST /orgs/{org}/seguridad/scim/tokens", s.acct(s.fresh(s.orgScimTokenCreate)))
		g.HandleFunc("POST /orgs/{org}/seguridad/scim/tokens/{id}/revocar", s.acct(s.orgScimTokenRevoke))
	})
	for k, v := range map[string]string{
		audit.ScimTokenCreated:   "Creó un token SCIM",
		audit.ScimTokenRevoked:   "Revocó un token SCIM",
		audit.ScimTokenRejected:  "Se rechazó un token SCIM",
		audit.ScimUserCreate:     "SCIM dio de alta a una persona",
		audit.ScimUserUpdate:     "SCIM actualizó a una persona",
		audit.ScimUserDeactivate: "SCIM desactivó a una persona",
		audit.ScimGroupCreate:    "SCIM creó un equipo",
		audit.ScimGroupUpdate:    "SCIM actualizó un equipo",
		audit.ScimGroupDelete:    "SCIM borró un equipo",
		audit.ScimGroupReject:    "SCIM no pudo poner a alguien en un equipo",
	} {
		auditLabels[k] = v
	}
}

// ScimVM es la pantalla Aprovisionamiento SCIM.
type ScimVM struct {
	OrgVM
	Base       string // /orgs/{org}/seguridad/scim
	BaseURL    string // la URL que se pega en el proveedor
	Tokens     []ScimTokenRow
	Events     []ScimEventRow
	Secret     string // token recién creado: se muestra una sola vez
	SecretName string
	Roles      []authz.Role
	TTLDays    []int
	Sync       accounts.IdentitySCIM
}

// ScimTokenRow es un token SCIM de la lista.
type ScimTokenRow struct {
	ID       uuid.UUID
	Name     string
	Role     authz.Role
	Expires  time.Time
	LastUsed time.Time
	Expired  bool
}

// ScimEventRow es un evento reciente de SCIM.
type ScimEventRow struct {
	At       time.Time
	Label    string
	Resource string
	Token    string
	IP       string
	Denied   bool
}

func (s *Server) scimVM(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization) (ScimVM, error) {
	ctx := r.Context()
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "seguridad", "Aprovisionamiento SCIM")
	seg := "/orgs/" + org.Slug + "/seguridad"
	base.Crumbs = []Crumb{{Label: "Organizaciones", Href: "/orgs"}, {Label: org.Name, Href: "/orgs/" + org.Slug}, {Label: "Seguridad", Href: seg}, {Label: "Aprovisionamiento SCIM"}}
	vm := ScimVM{OrgVM: base, Base: seg + "/scim", BaseURL: strings.TrimRight(s.cfg.BaseURL, "/") + "/scim/v2/" + org.Slug,
		Roles: []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer}, TTLDays: []int{30, 60, 90}}
	toks, err := s.accounts.ScimTokens(ctx, c, org)
	if err != nil {
		return vm, err
	}
	now := time.Now()
	for _, t := range toks {
		row := ScimTokenRow{ID: t.ID, Name: t.Name, Role: authz.Role(t.DefaultRole), Expires: t.ExpiresAt.Time, Expired: !t.ExpiresAt.Time.After(now)}
		if t.LastUsedAt.Valid {
			row.LastUsed = t.LastUsedAt.Time
		}
		vm.Tokens = append(vm.Tokens, row)
	}
	if vm.Sync, err = s.accounts.ScimStatus(ctx, c, org); err != nil {
		return vm, err
	}
	evs, err := s.accounts.ScimEvents(ctx, c, org)
	if err != nil {
		return vm, err
	}
	for _, e := range evs {
		label := auditLabel(e.Action)
		if e.Invitations > 0 {
			label += fmt.Sprintf(" · enlaces de invitación anulados: %d", e.Invitations)
		}
		vm.Events = append(vm.Events, ScimEventRow{At: e.At, Label: label, Resource: e.Resource, Token: e.Token, IP: e.IP, Denied: e.Result == audit.Denied})
	}
	return vm, nil
}

func (s *Server) orgScim(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return
	}
	vm, err := s.scimVM(w, r, u, c, org)
	if err != nil {
		s.finish(w, r, "/orgs/"+org.Slug+"/seguridad", err, "")
		return
	}
	s.render(w, r, http.StatusOK, scimPage(vm))
}

func (s *Server) orgScimTokenCreate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	back := "/orgs/" + org.Slug + "/seguridad/scim"
	days, err := strconv.Atoi(formVal(r, "dias"))
	if err != nil || days < 1 || days > int(accounts.ScimMaxTTL.Hours()/24) {
		s.finish(w, r, back, errString("El vencimiento va de 1 a 90 días."), "")
		return
	}
	raw, tok, err := s.accounts.CreateScimToken(r.Context(), c, org, formVal(r, "nombre"), time.Duration(days)*24*time.Hour, authz.Role(formVal(r, "rol")))
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	noStore(w) // el secreto sale una sola vez: nadie lo guarda
	vm, err := s.scimVM(w, r, u, c, org)
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	vm.Secret, vm.SecretName = raw, tok.Name
	s.render(w, r, http.StatusOK, scimPage(vm))
}

func (s *Server) orgScimTokenRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/seguridad/scim", s.accounts.RevokeScimToken(r.Context(), c, org, id), "Token SCIM revocado. El proveedor deja de poder aprovisionar con él.")
}
