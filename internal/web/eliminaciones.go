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
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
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

// PendingPurge es una petición abierta, para quien mira.
type PendingPurge struct {
	By   string
	At   time.Time
	Mine bool // la pidió quien mira: no la confirma él
	// Alone: nadie más del proyecto puede confirmarla. AloneFrom es desde cuándo la cumple entonces quien la pidió; cero con
	// Alone: la espera no ha empezado (tiene que volver a pedirlo).
	Alone     bool
	AloneFrom time.Time
}

// restart: quien mira la pidió con más gente y ahora está sola; repetirlo empieza la espera.
func (p PendingPurge) restart() bool { return p.Mine && p.Alone && p.AloneFrom.IsZero() }

// Ready dice si quien mira, moderando y sin haber escrito el texto, ya puede cumplirla.
func (p PendingPurge) Ready() bool {
	return !p.Mine || p.restart() || p.Alone && !time.Now().Before(p.AloneFrom)
}

// Note es lo que se dice de una petición abierta.
func (p PendingPurge) Note() string {
	switch {
	case !p.Mine && !p.Alone:
		return "Falta que la confirme otra persona con permiso. Si eliminas, la confirmas."
	case !p.Mine:
		return "No hay nadie más en el proyecto con permiso aparte de quien la pidió."
	case !p.Alone:
		return "La pediste tú: la tiene que confirmar otra persona con permiso."
	case p.restart():
		return "Ahora eres la única persona del proyecto con permiso: vuelve a pedirlo y los 7 días cuentan desde ese momento."
	case p.Ready():
		return "Eres la única persona con permiso y el plazo de 7 días ya pasó."
	}
	return "Eres la única persona con permiso: podrás eliminarlo a partir del " + p.AloneFrom.UTC().Format("2006-01-02 15:04") + " UTC, si quien lo escribió no lo reporta."
}

// purgeSummary es el rótulo de eliminar: de lo ajeno, pedirlo.
func purgeSummary(second bool, own string) string {
	if second {
		return "Pedir la eliminación"
	}
	return own
}

// confirmLabel es el texto del botón que cumple o repite una petición.
func (p PendingPurge) confirmLabel() string {
	if !p.Mine {
		return "Confirmar y eliminar"
	}
	if p.restart() {
		return "Volver a pedir"
	}
	return "Eliminar"
}

func (s *Server) pendingOf(ctx context.Context, row store.PurgeRequest, ask conv.PurgeAsk, viewer uuid.UUID) (PendingPurge, error) {
	out := PendingPurge{By: row.RequestedByName, At: row.RequestedAt.Time}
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
func (s *Server) pendingPurges(ctx context.Context, ref ProjectRef, viewer uuid.UUID, keep func(conv.Target) bool) (map[string]PendingPurge, error) {
	rows, err := s.conv.PurgeRequests(ctx, ref.Project.ID)
	if err != nil {
		return nil, err
	}
	out := map[string]PendingPurge{}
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
func (s *Server) auditPurgeRequest(r *http.Request, ref ProjectRef, u *store.User, subject string, err error) {
	var p *conv.PurgePending
	if !errors.As(err, &p) || !p.New {
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: audit.ConversationPurgeRequest, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"proyecto": ref.Project.Slug, "sujeto": subject}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
}

// reportOwnHref es a dónde reporta quien escribió c, si otra persona lo editó, ocultó, borró o pidió eliminar algo suyo; vacío
// si no.
func (s *Server) reportOwnHref(ctx context.Context, ref ProjectRef, c store.ConvComment, viewer uuid.UUID) (string, error) {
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

// PurgeReqRow es una petición en la página. Sin el texto.
type PurgeReqRow struct {
	ID          string
	What        string
	Where, Href string
	By          string
	At          time.Time
	Open        bool
	// De una cerrada: eliminada (con quién confirmó, vacío si no hizo falta) o descartada.
	Cancelled bool
	ClosedBy  string
	ClosedAt  time.Time

	Pending    PendingPurge
	Reported   bool
	Action     string      // a dónde va el formulario de confirmar; vacío: quien mira no confirma
	Fields     [][2]string // sus campos ocultos
	ReadHref   string      // dónde leer lo que se va a eliminar, para quien modera
	ReportHref string      // quien escribió el texto: reportarlo
	CanCancel  bool
}

// PurgeReqVM es la página de eliminaciones de un proyecto.
type PurgeReqVM struct {
	Page
	Ref       ProjectRef
	Moderator bool
	Enabled   bool // la instalación elimina lo borrado
	Open      []PurgeReqRow
	Closed    []PurgeReqRow
}

func (s *Server) purgeRequestsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	rows, err := s.conv.PurgeRequests(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las eliminaciones", err.Error())
		return
	}
	vm := PurgeReqVM{Ref: ref, Moderator: who.Moderator, Enabled: s.conv.PurgeEnabled}
	for _, row := range rows {
		item, show, err := s.purgeReqRow(ctx, ref, row, who)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las eliminaciones", err.Error())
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
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Eliminaciones", Crumb{Label: "Eliminaciones"})
	s.render(w, r, http.StatusOK, purgeRequestsView(vm))
}

// purgeReqRow arma una fila para who; show false: no es suya ni modera.
func (s *Server) purgeReqRow(ctx context.Context, ref ProjectRef, row store.PurgeRequest, who conv.Purger) (PurgeReqRow, bool, error) {
	var out PurgeReqRow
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
	out = PurgeReqRow{ID: row.ID.String(), Where: c.SubjectKind + " " + c.SubjectKey, By: row.RequestedByName, At: row.RequestedAt.Time,
		Open: !row.DoneAt.Valid && !row.CancelledAt.Valid}
	if k, found := s.conv.KindOf(c.SubjectKind); found {
		out.Where, out.Href = k.Label+" "+k.Ref(c.SubjectKey), ref.Base()+k.Path(c.SubjectKey)
	}
	history := ref.Base() + "/comentarios/" + c.ID.String() + "/historial"
	titles := ""
	switch t.Kind {
	case "version":
		out.What = "Una versión anterior"
	case "comment":
		out.What = "Un comentario borrado"
	case "review":
		out.What = "El resumen de una revisión"
		if t.Field == conv.ReviewResolution {
			out.What = "Cómo se resolvió un reparo"
		}
	case "summary":
		out.What = "El resumen de una revisión"
	default:
		out.What = "Un título anterior"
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

func (s *Server) purgeRequestCancel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	if !who.Moderator {
		s.fail(w, r, http.StatusForbidden, "Descartar es de quien modera", "Si el texto es tuyo y no quieres que se elimine, repórtalo.")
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
		s.avisoSet(w, "ok", "Petición descartada: no se elimina nada.")
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
