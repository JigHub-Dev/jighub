package web

// Eliminaciones pedidas (DECISIONES D111): eliminar para siempre un texto ajeno pide una segunda persona. La página enseña
// quién lo pidió, quién lo confirmó y cuándo, nunca qué decía. Quien modera confirma desde ella o desde el historial; quien
// escribió el texto ve lo suyo y puede reportarlo, y el reporte lo retiene. Los formularios de confirmar son los de eliminar
// (borrado.go): no hay otra vía.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// purgeApprovers son las personas con project.settings de un proyecto: las que pueden confirmar una eliminación
// (conv.Service.Moderators).
func (s *Server) purgeApprovers(ctx context.Context, project uuid.UUID) ([]uuid.UUID, error) {
	p, err := s.q.ProjectByID(ctx, project)
	if err != nil {
		return nil, err
	}
	ids, err := s.q.ListProjectModerators(ctx, store.ListProjectModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, id := range ids {
		u, err := s.q.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		if s.accountCan(ctx, u, authz.ProjectSettings, project) {
			out = append(out, id)
		}
	}
	return out, nil
}

// purgeLocals son las personas que moderan el proyecto por él o por su organización (conv.Service.LocalModerators).
func (s *Server) purgeLocals(ctx context.Context, project uuid.UUID) ([]uuid.UUID, error) {
	p, err := s.q.ProjectByID(ctx, project)
	if err != nil {
		return nil, err
	}
	return s.q.ListProjectOwnModerators(ctx, store.ListProjectOwnModeratorsParams{OrgID: p.OrgID, Visibility: p.Visibility, ProjectID: p.ID})
}

func (s *Server) pendingOf(ctx context.Context, row store.PurgeRequest, ask conv.PurgeAsk, viewer uuid.UUID) (vbase.PendingPurge, error) {
	out := vbase.PendingPurge{By: row.RequestedByName, At: row.RequestedAt.Time}
	if row.RequestedBy == nil {
		return out, nil
	}
	out.Mine = *row.RequestedBy == viewer
	a, err := s.conv.ApproversFor(ctx, ask, *row.RequestedBy)
	if err != nil {
		return out, err
	}
	if a.Known && len(a.Local) == 0 {
		out.Alone = true
		if out.AloneFrom, err = s.conv.AloneFrom(ctx, row, ask); err != nil {
			return out, err
		}
	}
	return out, nil
}

// pendingPurges son las peticiones abiertas que cumplen keep, por objetivo. Las usan las páginas desde las que se elimina.
func (s *Server) pendingPurges(ctx context.Context, ref vbase.ProjectRef, viewer uuid.UUID, keep func(conv.Target) bool) (map[string]vbase.PendingPurge, error) {
	rows, err := s.conv.PurgeRequests(ctx, ref.Project.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]vbase.PendingPurge{}
	for _, row := range rows {
		t, ok := conv.ParseTarget(row.Target)
		if !ok || row.DoneAt.Valid || row.CancelledAt.Valid || !keep(t) {
			continue
		}
		ask, err := s.conv.RequestText(ctx, row)
		if err != nil {
			return nil, err
		}
		if out[row.Target], err = s.pendingOf(ctx, row, ask, viewer); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// auditPurgeRequest anota una petición recién hecha (err es lo que devolvió la eliminación). Nunca el texto.
func (s *Server) auditPurgeRequest(r *http.Request, ref vbase.ProjectRef, u *store.User, subject string, err error) {
	var p *conv.PurgePending
	if !errors.As(err, &p) || !p.New {
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurgeRequest, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"proyecto": ref.Project.Slug, "sujeto": subject}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
}

// reportOwnHref es a dónde reporta quien escribió c, si otra persona lo editó, ocultó, borró o pidió eliminar algo suyo; vacío
// si no.
func (s *Server) reportOwnHref(ctx context.Context, ref vbase.ProjectRef, c store.ConvComment, viewer uuid.UUID) (string, error) {
	href := ref.Base() + "/comentarios/" + c.ID.String() + "/reportar"
	wrote, err := s.conv.IsWriter(ctx, c, viewer)
	if err != nil {
		return "", err
	}
	if !wrote { // puede haber escrito una revisión de ese cambio que se pidió eliminar
		asked, err := s.conv.AskedOfReview(ctx, c, viewer)
		if err != nil || !asked {
			return "", err
		}
		return href, nil
	}
	touched, err := s.conv.TouchedByOthers(ctx, c)
	if err != nil || !touched {
		return "", err
	}
	return href, nil
}

func (s *Server) purgeRequestsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	rows, err := s.conv.PurgeRequests(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgCElimNoLeimos.T(ctx), idioma.Mensaje(ctx, err))
		return
	}
	vm := vcuentas.PurgeReqVM{Ref: ref, Moderator: who.Moderator, Enabled: s.conv.PurgeEnabled}
	for _, row := range rows {
		item, show, err := s.purgeReqRow(ctx, ref, row, who)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.OrgCElimNoLeimos.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
		switch {
		case !show:
		case item.Open:
			vm.Open = append(vm.Open, item)
		default:
			vm.Closed = append(vm.Closed, item)
		}
	}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.OrgCEliminaciones.T(ctx), vbase.Crumb{Label: textos.OrgCEliminaciones.T(ctx)})
	s.render(w, r, http.StatusOK, vcuentas.PurgeRequestsView(vm))
}

// purgeReqRow arma una fila para who; show false: no es suya ni modera.
func (s *Server) purgeReqRow(ctx context.Context, ref vbase.ProjectRef, row store.PurgeRequest, who conv.Purger) (vcuentas.PurgeReqRow, bool, error) {
	var out vcuentas.PurgeReqRow
	t, ok := conv.ParseTarget(row.Target)
	if !ok {
		return out, false, nil
	}
	ask, err := s.conv.RequestText(ctx, row)
	if err != nil {
		return out, false, err
	}
	c := ask.Text
	wrote, err := s.conv.Writes(ctx, ask, who.UserID)
	if err != nil || !wrote && !who.Moderator {
		return out, false, err
	}
	out = vcuentas.PurgeReqRow{ID: row.ID.String(), Where: c.SubjectKind + " " + c.SubjectKey, By: row.RequestedByName, At: row.RequestedAt.Time,
		Open: !row.DoneAt.Valid && !row.CancelledAt.Valid}
	if k, found := s.conv.KindOf(c.SubjectKind); found {
		out.Where, out.Href = k.Label+" "+k.Ref(c.SubjectKey), ref.Base()+k.Path(c.SubjectKey)
	}
	history := ref.Base() + "/comentarios/" + c.ID.String() + "/historial"
	titles := ""
	switch t.Kind {
	case "version":
		out.What = textos.OrgCElimVersionAnterior.T(ctx)
	case "comment":
		out.What = textos.OrgCElimComentarioBorrado.T(ctx)
	case "review":
		out.What = textos.OrgCElimResumenRevision.T(ctx)
		if t.Field == conv.ReviewResolution {
			out.What = textos.OrgCElimComoSeResolvio.T(ctx)
		}
	case "summary":
		out.What = textos.OrgCElimResumenRevision.T(ctx)
	default:
		out.What = textos.OrgCElimTituloAnterior.T(ctx)
		section := "issues"
		if t.Subject == "proposal" {
			section = "propuestas"
		}
		titles = ref.Base() + "/" + section + "/" + strconv.Itoa(t.Number) + "/titulos"
	}
	switch {
	case row.CancelledAt.Valid:
		out.Cancelled, out.ClosedBy, out.ClosedAt = true, row.CancelledByName, row.CancelledAt.Time
		return out, true, nil
	case row.DoneAt.Valid:
		out.ClosedBy, out.ClosedAt = row.ConfirmedByName, row.DoneAt.Time
		return out, true, nil
	}
	if out.Pending, err = s.pendingOf(ctx, row, ask, who.UserID); err != nil {
		return out, false, err
	}
	if out.Reported, err = s.conv.Reported(ctx, c); err != nil {
		return out, false, err
	}
	if wrote {
		out.ReportHref = ref.Base() + "/comentarios/" + c.ID.String() + "/reportar"
		return out, true, nil
	}
	out.CanCancel = true
	switch t.Kind {
	case "version":
		out.ReadHref = history
		out.Action = ref.Base() + "/comentarios/" + c.ID.String() + "/versiones/" + strconv.FormatInt(t.Revision, 10) + "/borrar"
	case "comment":
		out.ReadHref = history
		out.Action, out.Fields = ref.Base()+"/ajustes/borrado/eliminar", [][2]string{{"id", c.ID.String()}}
	case "review":
		out.ReadHref = ref.Base() + "/cambio/" + c.SubjectKey + "/revision#rev-" + t.Review.String()
		out.Action = ref.Base() + "/revision/" + t.Review.String() + "/eliminar"
		out.Fields = [][2]string{{"campo", t.Field}}
	case "summary":
		out.ReadHref = ref.Base() + "/cambio/" + c.SubjectKey + "#conversacion"
		out.Action = ref.Base() + "/cambio/" + c.SubjectKey + "/resumenes/" + strconv.FormatInt(t.Event, 10) + "/eliminar"
	default:
		out.ReadHref = titles
		out.Action = titles + "/borrar"
		out.Fields = [][2]string{{"cambio", strconv.FormatInt(t.Event, 10)}, {"campo", t.Field}}
	}
	if out.Reported || !out.Pending.Ready() || t.Kind == "comment" && !s.conv.PurgesByHand(c.SubjectKind) {
		out.Action = ""
	}
	return out, true, nil
}

func (s *Server) purgeRequestCancel(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	if !who.Moderator {
		s.fail(w, r, http.StatusForbidden, textos.OrgCElimSoloModera.T(ctx), textos.OrgCElimReportalo.T(ctx))
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/eliminaciones"
	done, err := s.conv.CancelPurgeRequest(ctx, ref.Project.ID, id, who)
	if err != nil {
		s.purgeFail(w, r, to, err)
		return
	}
	if done {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurgeCancel, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"proyecto": ref.Project.Slug, "peticion": id.String()}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
		s.avisoSet(w, "ok", textos.OrgCElimDescartada.T(ctx))
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
