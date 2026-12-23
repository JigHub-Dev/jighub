package web

// Lo oculto o retirado, visto por su autora (con el motivo y una apelación), la cola de quien la revisa y los reportes de cada
// cual. Los datos, en internal/community/retiradas.go.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

const takedownsPath = "/moderacion/retiradas"

func (s *Server) registerRetiradas(g *http.ServeMux) {
	g.HandleFunc("GET /moderacion/retiradas", s.needUser(s.myTakedowns))
	g.HandleFunc("POST /moderacion/retiradas/{id}/apelar", s.needUser(s.appealTakedown))
	g.HandleFunc("POST /moderacion/retiradas/{id}/resolver", s.needUser(s.resolveTakedown))
	g.HandleFunc("GET /moderacion/mis-reportes", s.needUser(s.myReports))
}

// TakedownRow es una retirada en pantalla.
type TakedownRow struct {
	ID        string
	What      string
	Href      string
	Reason    string
	At        time.Time
	State     string
	Note      string // el motivo de la decisión sobre la apelación
	Appeal    string
	Appellant string // solo en la cola
	CanAppeal bool
}

// MyTakedownsVM es la lista de lo oculto o retirado de quien mira.
type MyTakedownsVM struct {
	Page
	Rows []TakedownRow
}

// OwnReportRow es un reporte visto por quien lo puso.
type OwnReportRow struct {
	What   string
	Href   string
	Reason string
	State  string
	At     time.Time
}

// MyReportsVM es la lista de reportes de quien mira.
type MyReportsVM struct {
	Page
	Rows []OwnReportRow
}

// takedownReason traduce el motivo guardado. Las acciones de la instalación lo guardan escrito a mano.
func takedownReason(k string) string {
	if k == "" {
		return "Quien modera no indicó un motivo."
	}
	if l := conv.ReasonLabel(k); l != "" {
		return l
	}
	return community.ReasonLabel(k)
}

// takedownWhat nombra lo retirado y, si hay a dónde ir, lo enlaza.
func (s *Server) takedownWhat(t community.Takedown, p community.TakedownPlace) (what, href string) {
	full, base := "", ""
	if p.Org != "" && p.Project != "" {
		full, base = ui.FullName(p.Org, p.Project), "/"+p.Org+"/"+p.Project
	}
	switch t.Kind {
	case "comment":
		what = "Un comentario"
		if p.Role == "description" {
			what = "Una descripción"
		}
		if full != "" {
			what += " en " + full
		}
		if k, ok := s.conv.KindOf(p.SubjectKind); ok && base != "" {
			anchor := "#c-" + t.Ref
			if p.Role == "description" {
				anchor = "#descripcion"
			}
			href = base + k.Path(p.SubjectKey) + anchor
			if k.Ref != nil {
				what += " (" + k.Ref(p.SubjectKey) + ")"
			}
		}
	case "discussion":
		n := strconv.Itoa(int(p.Discussion))
		what = "La discusión #" + n + " de " + full
		href = base + "/discusiones/" + n
	case "wiki-image":
		what = "Una imagen de la wiki de " + full
		if base != "" {
			href = base + "/wiki"
		}
	case "help-offer":
		what = "Un ofrecimiento de ayuda en " + full
		if base != "" {
			href = base + "/ofrecimientos"
		}
	case "snippet", "snippet-comment":
		what = "Un fragmento"
		if t.Kind == "snippet-comment" {
			what = "Un comentario en un fragmento"
		}
		if p.Snippet != "" {
			href = fragmentHref(p.Snippet)
		}
	case "project":
		what = "El proyecto " + full
	case "project-text":
		what, href = "La descripción y los temas de "+full, base
	case "profile":
		what = "Los datos públicos del perfil"
		if p.Owner != "" {
			what, href = what+" @"+p.Owner, "/u/"+p.Owner
		}
	case "org-design":
		what = "El diseño de la página de la organización " + p.Org
	case "org-page":
		what = "Contenido de la página de la organización " + p.Org
	case "list":
		what = "El nombre y la descripción de una lista"
	case "collection":
		what = "El nombre y la descripción de una colección"
	}
	return what, href
}

// takedownRows prepara las filas. u es quien mira: de ella depende si puede apelar.
func (s *Server) takedownRows(ctx context.Context, list []community.Takedown, u store.User) ([]TakedownRow, error) {
	ids := make([]uuid.UUID, len(list))
	for i, t := range list {
		ids[i] = t.ID
	}
	places, err := s.com.TakedownPlaces(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]TakedownRow, len(list))
	for i, t := range list {
		p := places[t.ID]
		row := TakedownRow{ID: t.ID.String(), Reason: takedownReason(t.Reason), At: t.CreatedAt, Note: t.OutcomeNote, Appeal: t.Appeal, Appellant: p.Appellant}
		row.What, row.Href = s.takedownWhat(t, p)
		switch {
		case t.Outcome == "restaurada":
			row.State = "Restaurado tras tu apelación"
		case t.RestoredAt != nil:
			row.State = "Restaurado"
		case t.Outcome == "mantenida":
			row.State = "Apelación revisada: se mantiene"
		case t.AppealedAt != nil:
			row.State = "Apelación pendiente"
		default:
			row.State = "Oculto o retirado"
		}
		if t.Outcome == "" {
			row.Note = ""
		}
		// Quien escribió (un agente) lo ve, pero apela la persona o la organización que responde.
		row.CanAppeal = u.Kind != "agent" && t.RestoredAt == nil && t.AppealedAt == nil &&
			(t.UserID != nil && *t.UserID == u.ID || t.OrgID != nil && (t.AuthorID == nil || *t.AuthorID != u.ID))
		out[i] = row
	}
	return out, nil
}

// appealRows es la cola de apelaciones de lo oculto. Si no se puede leer, el resto de la cola se enseña igual.
func (s *Server) appealRows(ctx context.Context, u store.User, projectID *uuid.UUID) []TakedownRow {
	list, err := s.com.PendingAppeals(ctx, u, projectID)
	var rows []TakedownRow
	if err == nil {
		rows, err = s.takedownRows(ctx, list, u)
	}
	if err != nil {
		slog.ErrorContext(ctx, "moderación: no se leyeron las apelaciones de lo oculto", "error", err)
	}
	return rows
}

func (s *Server) myTakedowns(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	vm := MyTakedownsVM{Page: s.liteUser(w, r, &u, "", "Lo oculto o retirado", Crumb{Label: "Lo oculto o retirado"})}
	list, err := s.com.TakedownsOf(ctx, u)
	if err == nil {
		vm.Rows, err = s.takedownRows(ctx, list, u)
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer lo oculto o retirado", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, takedownsPage(vm))
}

func (s *Server) myReports(w http.ResponseWriter, r *http.Request, u store.User) {
	vm := MyReportsVM{Page: s.liteUser(w, r, &u, "", "Mis reportes", Crumb{Label: "Mis reportes"})}
	list, err := s.com.ReportsOf(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus reportes", err.Error())
		return
	}
	for _, x := range list {
		row := OwnReportRow{What: ownReportWhat(x.Kind), Href: x.Href, Reason: community.ReasonLabel(x.Reason), At: x.CreatedAt, State: "Sin revisar todavía"}
		switch x.State {
		case "resuelto":
			row.State = "Revisado: se actuó"
		case "descartado":
			row.State = "Revisado: no se actuó"
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, http.StatusOK, myReportsPage(vm))
}

// ownReportWhat nombra la clase de lo reportado. No se usa la etiqueta guardada: puede llevar el título de algo ya oculto.
func ownReportWhat(kind string) string {
	switch kind {
	case "user":
		return "Una cuenta"
	case "project":
		return "Un proyecto"
	case "org":
		return "Una organización"
	case "discussion":
		return "Una discusión"
	case "comment":
		return "Un comentario"
	case "issue":
		return "Un issue"
	case "proposal":
		return "Una propuesta"
	case "app":
		return "Una aplicación"
	case "snippet":
		return "Un fragmento"
	case "snippet-comment":
		return "Un comentario en un fragmento"
	case "package":
		return "Un paquete"
	case "list":
		return "Una lista"
	case "collection":
		return "Una colección"
	case "wiki-image":
		return "Una imagen de la wiki"
	case "help-offer":
		return "Un ofrecimiento de ayuda"
	case "wiki-suggestion":
		return "Una sugerencia para la wiki"
	case "attachment":
		return "Un archivo adjunto"
	}
	return "Un enlace o contenido"
}

// takedownAudit apunta lo que se hizo con una apelación.
func (s *Server) takedownAudit(r *http.Request, t community.Takedown, u store.User, action string) {
	org := t.OrgID
	if t.ProjectID != nil {
		if p, err := s.q.GetProjectByID(r.Context(), *t.ProjectID); err == nil {
			org = &p.OrgID
		}
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: org, Action: action, ResourceKind: "takedown", ResourceID: t.ID.String(), IP: clientIP(r),
		Detail: map[string]any{"clase": t.Kind}}.By(authz.ActorOf(u)))
}

func (s *Server) appealTakedown(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	t, err := s.com.AppealTakedown(ctx, id, u, r.PostFormValue("texto"))
	if errors.Is(err, community.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err == nil {
		s.takedownAudit(r, t, u, "moderation.takedown.appeal")
		s.notifyAppeal(ctx, t)
	}
	s.finish(w, r, takedownsPath, comErr(err), "Apelación enviada: la revisa quien modera y te avisamos en jighub.")
}

// notifyAppeal avisa a quienes pueden decidir. Si falla, la apelación sigue en su cola.
func (s *Server) notifyAppeal(ctx context.Context, t community.Takedown) {
	ids, err := s.com.TakedownReviewers(ctx, t)
	href := "/moderacion"
	if err == nil && t.ProjectLevel() {
		var places map[uuid.UUID]community.TakedownPlace
		if places, err = s.com.TakedownPlaces(ctx, []uuid.UUID{t.ID}); err == nil {
			// Quien administra la instalación sin mantener el proyecto lo encuentra en la cola de la instalación.
			if p := places[t.ID]; p.Org != "" && p.Project != "" {
				href = "/" + p.Org + "/" + p.Project + "/moderacion"
			}
		}
	}
	if err == nil {
		err = s.com.NotifyAppeal(ctx, t, ids, href)
	}
	if err != nil {
		slog.ErrorContext(ctx, "moderación: no se avisó de una apelación", "error", err)
	}
}

func (s *Server) resolveTakedown(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	note, decision := r.PostFormValue("motivo"), r.PostFormValue("decision")
	to := local(r.PostFormValue("volver"), "/moderacion")
	// Solo quien puede decidir llega a saber algo de la retirada.
	t, err := s.com.Takedown(ctx, id)
	if err == nil {
		var ids []uuid.UUID
		if ids, err = s.com.TakedownReviewers(ctx, t); err == nil && (u.Kind == "agent" || !slices.Contains(ids, u.ID)) {
			err = community.ErrNotFound
		}
	}
	if errors.Is(err, community.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	switch decision {
	case "mantener":
		if t, err = s.com.KeepTakedown(ctx, id, u, note); err == nil {
			s.takedownAudit(r, t, u, "moderation.takedown.keep")
		}
		s.finish(w, r, to, comErr(err), "Se mantiene: quien apeló lo verá con tu motivo.")
	case "restaurar":
		if t, err = s.com.PrepareRestore(ctx, id, u, note); err == nil {
			if err = s.restoreTakedown(r, t, u); err == nil {
				err = s.com.FinishRestore(ctx, id)
			}
			if err == nil {
				s.takedownAudit(r, t, u, "moderation.takedown.restore")
			}
		}
		s.finish(w, r, to, comErr(err), "Restaurado. Quien apeló lo verá con tu motivo.")
	default:
		s.finish(w, r, to, errString("Elige mantener o restaurar."), "")
	}
}

// restoreTakedown vuelve a enseñar lo retirado por el mismo camino que su botón de restaurar.
func (s *Server) restoreTakedown(r *http.Request, t community.Takedown, u store.User) error {
	ctx := r.Context()
	ref, err := uuid.Parse(t.Ref)
	if err != nil {
		return err
	}
	switch t.Kind {
	case "snippet":
		_, err = s.frags().Show(ctx, ref)
		return err
	case "snippet-comment":
		_, err = s.frags().ShowComment(ctx, ref)
		return err
	case "comment", "discussion", "wiki-image", "help-offer":
		if t.ProjectID == nil {
			return errString("Ese proyecto ya no existe.")
		}
	default:
		return s.accounts.UndoModeration(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, ref)
	}
	p, err := s.q.GetProjectByID(ctx, *t.ProjectID)
	if err != nil {
		return err
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return err
	}
	proj := ProjectRef{Org: org, Project: p}
	switch t.Kind {
	case "help-offer":
		_, err = s.com.SetHelpOfferHidden(ctx, p, ref, u.ID, false)
		return err
	case "comment":
		c, err := s.conv.Comment(ctx, ref)
		if err != nil {
			return err
		}
		prev, err := s.conv.ShowComment(ctx, ref, u.ID)
		if errors.Is(err, conv.ErrOwnRestore) {
			return errString(firstUpper(err.Error()) + ".")
		}
		if err == nil && prev != nil && prev.Reason == "spam" {
			s.unmarkSpam(ctx, proj, c, u)
		}
		return err
	case "wiki-image":
		err = s.wiki.ShowImage(ctx, p, wikiWho(&u), ref)
		if err != nil {
			return errString("No se pudo restaurar esa imagen: " + err.Error())
		}
		return nil
	}
	return s.restoreDiscussion(r, proj, t, u)
}

func (s *Server) restoreDiscussion(r *http.Request, ref ProjectRef, t community.Takedown, u store.User) error {
	ctx := r.Context()
	places, err := s.com.TakedownPlaces(ctx, []uuid.UUID{t.ID})
	if err != nil {
		return err
	}
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: ref.Project.ID, Number: places[t.ID].Discussion})
	if err != nil {
		return err
	}
	ok, err := s.canShowDiscussion(ctx, ref, d, u.ID)
	if err != nil {
		return err
	}
	if !ok {
		return errString("La ocultó otra persona y escribiste en ella: la restaura otra.")
	}
	if !d.Hidden {
		return nil
	}
	if err := s.q.ShowDiscussion(ctx, store.ShowDiscussionParams{ProjectID: d.ProjectID, Number: d.Number}); err != nil {
		return err
	}
	s.auditDiscussionState(r, ref, u, d, "mostrar")
	s.announceDiscussionState(ctx, ref, u, d, "mostrar")
	if d.ConvertedIssue == nil {
		return nil
	}
	// La copia en el issue se ocultó con la discusión y no tiene retirada propia: vuelve con ella.
	issue := conv.Subject{Project: convProject(ref), Kind: "issue", Key: strconv.Itoa(int(*d.ConvertedIssue))}
	copyID, err := s.conv.EnsureDescriptionID(ctx, issue)
	if err != nil {
		return err
	}
	if own, err := s.com.HasLiveTakedown(ctx, "comment", copyID.String()); err != nil || own {
		return err
	}
	_, err = s.conv.ShowComment(ctx, copyID, u.ID)
	if errors.Is(err, conv.ErrOwnRestore) {
		return nil
	}
	return err
}
