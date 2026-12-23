package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// D36 en la web: qué puede hacer con un issue o una discusión quien lo abrió, y con lo bloqueado quien no hace triaje. La regla
// de los issues es issues.RightsOf; las discusiones comparten issues.ClosedByOther.

var (
	errDiscussionLocked = errors.New("la discusión está bloqueada")
	errDiscussionClosed = errors.New("la discusión la cerró otra persona")
)

func init() {
	for k, v := range map[string]string{
		"issue-autor-bloqueado":  "El issue está bloqueado: solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción. Puedes borrar tus comentarios, pero no editarlos.",
		"issue-autor-comentario": "El issue está bloqueado: puedes borrar tus comentarios, pero no editarlos.",
		"issue-autor-cerrado":    "Este issue lo cerró otra persona, así que solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción. Si crees que debe seguir abierto, dilo en un comentario.",
		"discusion-bloqueada":    "La discusión está bloqueada: puedes borrar tus comentarios, pero no editarlos ni reabrirla.",
		"discusion-cerrada":      "Esta discusión la cerró otra persona: solo quien modera puede reabrirla o cambiar su texto.",
		"issue-autor-motivo":     "Para reabrirlo, escribe en el comentario qué sigue fallando.",
		"issue-autor-movido":     "El issue se transfirió a otro proyecto: aquí solo lo cambia quien mantiene el proyecto.",
	} {
		flashTexts[k] = [2]string{"aviso", v}
	}
}

func (s *Server) issueRights(ctx context.Context, ref vbase.ProjectRef, u store.User, i issues.Issue) (issues.Rights, error) {
	return s.issues.RightsOf(ctx, convProject(ref), i, convActor(u), s.can(ctx, &u, authz.ProjectLand, ref))
}

// reopenIssue reabre si la regla deja (en un issue ya abierto, issues.ErrState). `explained` es si con la petición llegó un
// comentario: quien reabre lo que cerró un cambio tiene que decir qué sigue fallando.
func (s *Server) reopenIssue(ctx context.Context, ref vbase.ProjectRef, u store.User, i issues.Issue, explained bool) error {
	return s.issues.ReopenAs(ctx, convProject(ref), i.Number, convActor(u), s.can(ctx, &u, authz.ProjectLand, ref), explained)
}

// textWrite es por qué u no puede cambiar ese texto de un issue o una discusión por las rutas genéricas de comentarios (editar y
// marcar casillas), que sirven tanto a la descripción como a los comentarios. Si puede, devuelve el contexto con el que escribir:
// en un issue la regla se vuelve a mirar en la transacción que escribe.
func (s *Server) textWrite(ctx context.Context, ref vbase.ProjectRef, u store.User, c store.ConvComment) (context.Context, error) {
	if c.SubjectKind != "issue" && c.SubjectKind != "discussion" {
		return ctx, nil
	}
	n, err := strconv.Atoi(c.SubjectKey)
	if err != nil {
		return ctx, err
	}
	description := c.Role == "description"
	if c.SubjectKind == "discussion" {
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: ref.Project.ID, Number: int32(n)})
		if err != nil {
			return ctx, err
		}
		free := s.canModerate(ctx, &u, ref) || s.can(ctx, &u, authz.ProjectLand, ref)
		// La regla se vuelve a mirar, con la fila bloqueada, en la transacción que escribe.
		guard := func(ctx context.Context, q store.Querier) error {
			d, err := q.LockDiscussion(ctx, store.LockDiscussionParams{ProjectID: ref.Project.ID, Number: int32(n)})
			if err != nil {
				return err
			}
			return discussionRule(d, u.ID, free, description)
		}
		return conv.WithGuard(ctx, guard), discussionRule(d, u.ID, free, description)
	}
	i, err := s.issues.Get(ctx, convProject(ref), n)
	if err != nil {
		return ctx, err
	}
	rights, err := s.issueRights(ctx, ref, u, i)
	if err != nil {
		return ctx, err
	}
	why := rights.EditComments
	if description {
		why = rights.Rewrite
	}
	triage := s.can(ctx, &u, authz.ProjectLand, ref)
	return conv.WithGuard(ctx, s.issues.TextGuard(convProject(ref), n, convActor(u), triage, !description)), why
}

// discussionRefusal es la regla de los issues para una discusión. Sin triaje ni moderación, en una bloqueada no se edita ni se
// reabre; y quien la abrió no reabre ni reescribe lo que cerró otra persona. `text` es reescribir la descripción o reabrir; si no,
// es editar un comentario.
func (s *Server) discussionRefusal(ctx context.Context, ref vbase.ProjectRef, u store.User, d store.Discussion, text bool) error {
	return discussionRule(d, u.ID, s.canModerate(ctx, &u, ref) || s.can(ctx, &u, authz.ProjectLand, ref), text)
}

// discussionRule es discussionRefusal con los permisos ya mirados (`free`: modera o hace triaje).
func discussionRule(d store.Discussion, user uuid.UUID, free, text bool) error {
	if free {
		return nil
	}
	if d.Locked {
		return errDiscussionLocked
	}
	var by uuid.UUID
	if d.ClosedBy != nil {
		by = *d.ClosedBy
	}
	if text && d.State == "cerrada" && issues.ClosedByOther(by, user) {
		return errDiscussionClosed
	}
	return nil
}

// isTextRefusal dice si err es la regla de quién escribe en un issue o una discusión.
func isTextRefusal(err error) bool {
	return slices.ContainsFunc([]error{errDiscussionLocked, errDiscussionClosed, issues.ErrAuthorClosed, issues.ErrAuthorLocked, issues.ErrAuthorEdit, issues.ErrNotAuthor, issues.ErrAuthorMoved},
		func(e error) bool { return errors.Is(err, e) })
}

func (s *Server) refuseIssueText(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, err error) {
	code := issueFlash(err)
	switch {
	case errors.Is(err, errDiscussionLocked):
		code = "discusion-bloqueada"
	case errors.Is(err, errDiscussionClosed):
		code = "discusion-cerrada"
	}
	if wantsJSON(r) {
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": flashTexts[code][1]})
		return
	}
	s.setFlash(w, code)
	http.Redirect(w, r, backTo(r, ref), http.StatusSeeOther)
}
