package web

// Colaboradores externos de una organización (docs/diseno/colaboradores-externos.md). Solo dueños; quitar un acceso, quitarlos
// todos y pasar a miembro piden confirmar quién eres.

import (
	"context"
	"encoding/csv"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hojacsv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/externos", s.acct(s.outsideList))
		g.HandleFunc("GET /orgs/{org}/externos.csv", s.acct(s.outsideCSV))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/acceso/{rid}/quitar", s.acct(s.outsideRoleRemove))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/quitar", s.acct(s.outsideRemove))
		g.HandleFunc("POST /orgs/{org}/externos/{uid}/miembro", s.acct(s.outsideToMember))
		g.HandleFunc("POST /orgs/{org}/externos/invitaciones/{id}/retirar", s.acct(s.outsideInviteRevoke))
	})
	vbase.AuditText(audit.OutsideRemoved, textos.ProyectoAjustesAuditExtQuitado)
	vbase.AuditText(audit.OutsideExported, textos.ProyectoAjustesAuditExtExportado)
}

// outsideOrg carga la organización y deja pasar solo a sus dueños.
func (s *Server) outsideOrg(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return org, role, false
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.OrgMembersManage, authz.OrgRes(org.ID)) {
		s.fail(w, r, http.StatusForbidden, textos.ProyectoAjustesExtSoloDuenos.T(r.Context()), textos.ProyectoAjustesExtSoloDuenosDetalle.T(r.Context()))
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
	vm := vbase.OutsideVM{OrgVM: s.orgBase(w, r, u, c, org, role, "externos", textos.ProyectoAjustesExtTitulo.T(ctx)), PageNum: max(page, 1)}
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
	ids := make([]uuid.UUID, len(rows))
	for i, o := range rows {
		ids[i] = o.ID
	}
	left := s.leftBehind(ctx, c.Actor, leftQuery{Accounts: ids, Org: &org.ID, Keys: true})
	for _, o := range rows {
		row := vbase.OutsideRow{UserID: o.ID, Handle: o.Handle, Name: o.DisplayName, Agent: o.Kind == "agent", Disabled: o.DisabledAt.Valid}
		switch {
		case o.OrgAgent:
			row.Note = textos.ProyectoAjustesExtAgenteEsta.T(ctx)
		case o.Responsible != "":
			row.Note = textos.ProyectoAjustesExtAgenteDe.T(ctx, o.Responsible)
		case row.Agent:
			row.Note = textos.ProyectoAjustesExtAgenteOtra.T(ctx)
		}
		for _, a := range o.Access {
			until := outsideLimit(ctx, a.ExpiresAt)
			row.Access = append(row.Access, vbase.OutsideAccessRow{RoleID: a.RoleID, Project: a.Name, Href: "/" + org.Slug + "/" + a.Slug,
				Role: authz.Role(a.Role), Since: a.CreatedAt.Time, By: a.GrantedBy, Expires: until})
		}
		row.Left = left[o.ID]
		vm.Rows = append(vm.Rows, row)
	}
	for _, i := range named {
		until := outsideLimit(ctx, i.AccessExpiresAt)
		vm.Invites = append(vm.Invites, vbase.OutsideInvite{ID: i.ID, ProjectID: i.ProjectID, Project: i.Slug, ByName: true, Handle: i.Handle,
			Agent: i.Kind == "agent", Role: authz.Role(i.Role), Expires: i.ExpiresAt.Time, AccessUntil: until})
	}
	for _, i := range links {
		until := outsideLimit(ctx, i.AccessExpiresAt)
		vm.Invites = append(vm.Invites, vbase.OutsideInvite{ID: i.ID, ProjectID: i.ProjectID, Project: i.Slug, Note: i.Note, CreatedBy: i.CreatedHandle,
			Claimed: i.ClaimedHandle, Role: authz.Role(i.Role), Expires: i.ExpiresAt.Time, AccessUntil: until})
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vbase.OutsidePageView(vm))
}

// outsideLimit es hasta cuándo vale un acceso; vacío si no caduca.
func outsideLimit(ctx context.Context, t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return idioma.Limite(ctx, t.Time.UTC())
}

func (s *Server) outsideReadFail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "no se pudieron leer los colaboradores externos", "error", err)
	s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesExtNoLeidos.T(r.Context()), textos.ProyectoAjustesExtMiraRegistro.T(r.Context()))
}

func (s *Server) outsideCSV(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.outsideOrg(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := s.accounts.ExportOutside(ctx, c, org)
	if err != nil {
		s.outsideReadFail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s-%s.csv"`, textos.ProyectoAjustesExtCsvArchivo.T(ctx), org.Slug, time.Now().UTC().Format("20060102")))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{textos.ProyectoAjustesExtCsvUsuario.T(ctx), textos.ProyectoAjustesExtCsvNombre.T(ctx), textos.ProyectoAjustesExtCsvTipo.T(ctx), textos.ProyectoAjustesExtCsvResponsable.T(ctx), textos.ProyectoAjustesExtCsvEstado.T(ctx), textos.ProyectoAjustesExtCsvProyecto.T(ctx), textos.ProyectoAjustesExtCsvRol.T(ctx), textos.ProyectoAjustesExtCsvDesde.T(ctx), textos.ProyectoAjustesExtCsvDadoPor.T(ctx), textos.ProyectoAjustesExtCsvCaduca.T(ctx)})
	for _, o := range rows {
		state := textos.ProyectoAjustesExtCsvActiva.T(ctx)
		if o.DisabledAt.Valid {
			state = textos.ProyectoAjustesExtCsvDesactivada.T(ctx)
		}
		for _, a := range o.Access {
			until := ""
			if at := accounts.OutsideExpires(a); at != nil {
				until = at.Format(time.RFC3339)
			}
			_ = cw.Write([]string{hojacsv.Celda(o.Handle), hojacsv.Celda(o.DisplayName), o.Kind, hojacsv.Celda(o.Responsible), state, hojacsv.Celda(a.Slug), a.Role,
				accounts.OutsideSince(a).Format(time.RFC3339), hojacsv.Celda(a.GrantedBy), until})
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
	s.finish(w, r, to, s.accounts.RemoveOutsideRole(r.Context(), c, org, uid, rid), textos.ProyectoAjustesExtAccesoQuitado.T(r.Context()))
}

func (s *Server) outsideRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, uid, to, ok := s.outsideTarget(w, r, c)
	if !ok {
		return
	}
	s.finish(w, r, to, s.accounts.RemoveOutside(r.Context(), c, org, uid), textos.ProyectoAjustesExtTodoQuitado.T(r.Context()))
}

func (s *Server) outsideToMember(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, uid, to, ok := s.outsideTarget(w, r, c)
	if !ok {
		return
	}
	role := authz.Role(formVal(r, "rol"))
	if !role.Valid() || role == authz.RoleOwner { // el cargo de dueño se propone desde Miembros
		s.fail(w, r, http.StatusBadRequest, textos.ProyectoAjustesExtRolNoValido.T(r.Context()), textos.ProyectoAjustesExtEligeRol.T(r.Context()))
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
	s.finish(w, r, "/orgs/"+org.Slug+"/externos", err, textos.ProyectoAjustesExtInvitacionRetirada.T(r.Context()))
}
