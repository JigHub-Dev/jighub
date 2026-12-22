package web

// Colaboradores externos de una organización (docs/diseno/colaboradores-externos.md). Solo dueños; quitar un acceso, quitarlos
// todos y pasar a miembro piden confirmar quién eres.

import (
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/externos", s.acct(s.outsideList))
		g.HandleFunc("GET /orgs/{org}/externos.csv", s.acct(s.outsideCSV))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/acceso/{rid}/quitar", s.acct(s.fresh(s.outsideRoleRemove)))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/quitar", s.acct(s.fresh(s.outsideRemove)))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/miembro", s.acct(s.fresh(s.outsideToMember)))
		g.HandleFunc("POST /orgs/{org}/externos/invitaciones/{id}/retirar", s.acct(s.outsideInviteRevoke))
	})
	auditLabels[audit.OutsideRemoved] = "Quitó todo el acceso a un colaborador externo"
	auditLabels[audit.OutsideExported] = "Descargó la lista de colaboradores externos"
}

// OutsideVM es la pestaña «Colaboradores externos».
type OutsideVM struct {
	OrgVM
	Rows    []OutsideRow
	Invites []OutsideInvite
	PageNum int
	More    bool
}

// OutsideRow es una cuenta externa. Note dice de quién responde un agente.
type OutsideRow struct {
	UserID   uuid.UUID
	Handle   string
	Name     string
	Note     string
	Agent    bool
	Disabled bool
	Access   []OutsideAccessRow
}

// OutsideAccessRow es un rol a su nombre en un proyecto.
type OutsideAccessRow struct {
	RoleID  uuid.UUID
	Project string
	Href    string
	Role    authz.Role
	Since   time.Time
	By      string
	Expires string // el día en que caduca, ya escrito; vacío si no caduca
}

// OutsideInvite es un enlace o una invitación por nombre a un proyecto que aún no dio acceso.
type OutsideInvite struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Project   string
	ByName    bool // invitación a una cuenta; si no, un enlace
	Handle    string
	Agent     bool
	Note      string
	CreatedBy string
	Claimed   string
	Role      authz.Role
	Expires   time.Time
	// AccessUntil es el día en que caducará el acceso que dará; vacío si no caduca.
	AccessUntil string
}

// outsideOrg carga la organización y deja pasar solo a sus dueños.
func (s *Server) outsideOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return org, role, false
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID)) {
		s.fail(w, r, http.StatusForbidden, "Solo para dueños", "Los colaboradores externos los ven y los cambian los dueños de la organización.")
		return org, role, false
	}
	return org, role, true
}

func (s *Server) outsideList(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.outsideOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	vm := OutsideVM{OrgVM: s.orgBase(w, r, u, c, org, role, "externos", "Colaboradores externos"), PageNum: max(page, 1)}
	vm.ByInvite = s.invitesAccepted()
	rows, more, err := s.accounts.OutsideCollaborators(ctx, c, org, vm.PageNum)
	if err != nil {
		s.outsideReadFail(w, r, err)
		return
	}
	links, named, err := s.accounts.OutsideInvites(ctx, c, org)
	if err != nil {
		s.outsideReadFail(w, r, err)
		return
	}
	vm.More = more
	for _, o := range rows {
		row := OutsideRow{UserID: o.ID, Handle: o.Handle, Name: o.DisplayName, Agent: o.Kind == "agent", Disabled: o.DisabledAt.Valid}
		switch {
		case o.OrgAgent:
			row.Note = "Agente de esta organización"
		case o.Responsible != "":
			row.Note = "Agente de @" + o.Responsible
		case row.Agent:
			row.Note = "Agente de otra organización"
		}
		for _, a := range o.Access {
			until, _ := accessDay(a.ExpiresAt)
			row.Access = append(row.Access, OutsideAccessRow{RoleID: a.RoleID, Project: a.Name, Href: "/" + org.Slug + "/" + a.Slug,
				Role: authz.Role(a.Role), Since: a.CreatedAt.Time, By: a.GrantedBy, Expires: until})
		}
		vm.Rows = append(vm.Rows, row)
	}
	for _, i := range named {
		until, _ := accessDay(i.AccessExpiresAt)
		vm.Invites = append(vm.Invites, OutsideInvite{ID: i.ID, ProjectID: i.ProjectID, Project: i.Slug, ByName: true, Handle: i.Handle,
			Agent: i.Kind == "agent", Role: authz.Role(i.Role), Expires: i.ExpiresAt.Time, AccessUntil: until})
	}
	for _, i := range links {
		until, _ := accessDay(i.AccessExpiresAt)
		vm.Invites = append(vm.Invites, OutsideInvite{ID: i.ID, ProjectID: i.ProjectID, Project: i.Slug, Note: i.Note, CreatedBy: i.CreatedHandle,
			Claimed: i.ClaimedHandle, Role: authz.Role(i.Role), Expires: i.ExpiresAt.Time, AccessUntil: until})
	}
	noStore(w)
	s.render(w, r, http.StatusOK, outsidePageView(vm))
}

func (s *Server) outsideReadFail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "no se pudieron leer los colaboradores externos", "error", err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los colaboradores externos", "Es un fallo nuestro; mira el registro del servidor.")
}

func (s *Server) outsideCSV(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.outsideOrg(w, r, c)
	if !ok {
		return
	}
	rows, err := s.accounts.ExportOutside(r.Context(), c, org)
	if err != nil {
		s.outsideReadFail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="externos-%s-%s.csv"`, org.Slug, time.Now().UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"usuario", "nombre", "tipo", "responsable", "estado", "proyecto", "rol", "desde_utc", "dado_por", "caduca_utc"})
	for _, o := range rows {
		state := "activa"
		if o.DisabledAt.Valid {
			state = "desactivada"
		}
		for _, a := range o.Access {
			until := ""
			if at := accounts.OutsideExpires(a); at != nil {
				until = at.Format(time.RFC3339)
			}
			_ = cw.Write([]string{csvCell(o.Handle), csvCell(o.DisplayName), o.Kind, csvCell(o.Responsible), state, csvCell(a.Slug), a.Role,
				accounts.OutsideSince(a).Format(time.RFC3339), csvCell(a.GrantedBy), until})
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		slog.ErrorContext(r.Context(), "descarga de colaboradores externos interrumpida", "error", err)
	}
}

// outsideTarget lee la organización y la cuenta de una acción sobre un colaborador externo.
func (s *Server) outsideTarget(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, uuid.UUID, string, bool) {
	org, _, ok := s.outsideOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return org, uuid.Nil, "", false
	}
	uid, err := uuid.Parse(r.PathValue("uid"))
	if err != nil {
		s.notFound(w, r)
		return org, uuid.Nil, "", false
	}
	return org, uid, "/orgs/" + org.Slug + "/externos", true
}

func (s *Server) outsideRoleRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, uid, to, ok := s.outsideTarget(w, r, c)
	if !ok {
		return
	}
	rid, err := uuid.Parse(r.PathValue("rid"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, to, s.accounts.RemoveOutsideRole(r.Context(), c, org, uid, rid), "Acceso quitado.")
}

func (s *Server) outsideRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, uid, to, ok := s.outsideTarget(w, r, c)
	if !ok {
		return
	}
	s.finish(w, r, to, s.accounts.RemoveOutside(r.Context(), c, org, uid), "Se le quitó todo el acceso a la organización.")
}

func (s *Server) outsideToMember(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, uid, to, ok := s.outsideTarget(w, r, c)
	if !ok {
		return
	}
	role := authz.Role(formVal(r, "rol"))
	if !role.Valid() || role == authz.RoleOwner { // el cargo de dueño se propone desde Miembros
		s.fail(w, r, http.StatusBadRequest, "Rol no válido", "Elige lector, contribuidor o mantenedor.")
		return
	}
	target, err := s.accounts.OutsideAccount(r.Context(), c, org, uid)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	msg, err := s.addOrgMember(r, u, c, org, target.ID, target.Handle, role)
	s.finish(w, r, to, err, msg)
}

// outsideInviteRevoke retira una invitación a un proyecto por los mismos caminos que los ajustes del proyecto.
func (s *Server) outsideInviteRevoke(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.outsideOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	pid, perr := uuid.Parse(formVal(r, "proyecto"))
	if err != nil || perr != nil {
		s.notFound(w, r)
		return
	}
	p, err := s.q.GetProjectByID(r.Context(), pid)
	if err != nil || p.OrgID != org.ID {
		s.notFound(w, r)
		return
	}
	if formVal(r, "tipo") == "nombre" {
		err = s.accounts.RevokeProjectInvite(r.Context(), c, p, id)
	} else {
		err = s.accounts.RevokeProjectLink(r.Context(), c, p, id)
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/externos", err, "Invitación retirada.")
}
