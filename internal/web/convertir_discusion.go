package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Convertir un issue en discusión y cambiar la categoría de una discusión (docs/COMUNIDAD-WEB.md). Las dos son de quien
// mantiene el proyecto (la ruta pide project.settings, persona o agente), la misma regla que convertir una discusión en issue.

func init() {
	auditLabels["moderation.issue.to_discussion"] = "Convirtió un issue en discusión"
	auditLabels["moderation.issue.undo_discussion"] = "Deshizo la conversión de un issue en discusión"
	auditLabels["discussion.release.open"] = "Abrió la discusión de una versión"
	auditLabels["moderation.discussion.category"] = "Cambió la categoría de una discusión"
	auditLabels["moderation.discussion.to_issue"] = "Convirtió una discusión en issue"
	auditLabels["moderation.discussion.edit"] = "Editó una discusión de otra persona"
	auditLabels["discussion.edit"] = "Editó una discusión"
	flashTexts["issue-convertido"] = [2]string{"aviso", "Este issue se convirtió en una discusión: el trabajo sigue allí."}
}

// IssueToDiscVM es lo de la ficha de un issue sobre su discusión.
type IssueToDiscVM struct {
	Number  int     // discusión en la que se convirtió; 0 si no
	Href    string  // vacío si quien mira no puede abrirla
	CanUndo bool    // ofrecer «Deshacer la conversión»
	Cats    []CatVM // categorías a las que se puede convertir; vacío: no se ofrece
}

func (s *Server) issueToDiscVM(ctx context.Context, ref ProjectRef, u *store.User, i issues.Issue, transferred bool) (IssueToDiscVM, error) {
	var vm IssueToDiscVM
	became, born, err := conv.IssueDiscussions(ctx, s.q, ref.Project.ID, int32(i.Number))
	if err != nil {
		return vm, err
	}
	mod := s.canModerate(ctx, u, ref)
	// Deshecha, el issue vuelve a ser un issue y se puede convertir otra vez.
	if became != nil && !became.FromIssueUndone {
		// La de un issue que llegó por traslado está en otro proyecto: aquí no se nombra.
		if became.ProjectID == ref.Project.ID {
			vm.Number = int(became.Number)
			vm.CanUndo = mod && !transferred && ref.Project.DiscussionsOn && !discussionsLocked(ref.Project)
			if ref.Project.DiscussionsOn && (!became.Hidden || mod) {
				vm.Href = ref.Base() + "/discusiones/" + strconv.Itoa(vm.Number)
			}
		}
		return vm, nil
	}
	if born != nil || transferred || !mod || !ref.Project.DiscussionsOn || discussionsLocked(ref.Project) {
		return vm, nil
	}
	cats, err := s.com.Categories(ctx, ref.Project.ID)
	if err != nil {
		return vm, err
	}
	for _, c := range cats {
		if c.Archived || c.Kind == community.CatAnnouncement || community.RequiresPoll(c) {
			continue
		}
		vm.Cats = append(vm.Cats, CatVM{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind})
	}
	return vm, nil
}

func (s *Server) issueToDiscussion(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	if !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	i, ok := s.issueOf(w, r, ref)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := issueBase(ref, i.Number)
	if r.PostFormValue("confirmar") != "si" {
		s.finish(w, r, base, errString("Marca la casilla para confirmar la conversión."), "")
		return
	}
	if _, err := s.com.Categories(ctx, ref.Project.ID); err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	number, p, actor := int32(i.Number), convProject(ref), convActor(u)
	src, err := s.com.IssueSource(ctx, nil, ref.Project.ID, number)
	if err != nil {
		s.finish(w, r, base, comErr(err), "")
		return
	}
	body := src.Body
	if body != "" {
		body += conv.CopySeparator
	}
	body += fmt.Sprintf("Convertida desde el [issue #%d](%s), abierto por %s. Los comentarios anteriores siguen allí.", i.Number, base, src.AuthorName)
	opening, err := conv.ReadOpening(ctx, body)
	if err != nil {
		if errors.Is(err, conv.ErrTooLong) {
			err = errString(err.Error())
		}
		s.finish(w, r, base, err, "")
		return
	}
	lock, err := s.conv.LockOf(ctx, issues.Subject(p, i.Number))
	if err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	n, err := s.issues.ToDiscussion(ctx, p, i.Number, actor, func(ctx context.Context, q *store.Queries, row store.Issue) (int32, error) {
		d, err := s.com.OpenFromIssue(ctx, q, community.FromIssue{Project: ref.Project, Author: u, Category: formVal(r, "categoria"), Number: number,
			Want: src, Locked: row.Locked || lock != nil, BodyBytes: len(body)})
		if err != nil {
			return 0, err
		}
		if d.FromIssueUndone { // reusada: ya tiene su texto
			return d.Number, nil
		}
		return d.Number, s.conv.OpenCopyIn(ctx, q, discussionSubject(ref, d.Number), actor, opening)
	})
	if errors.Is(err, issues.ErrConverted) || errors.Is(err, issues.ErrFromDiscussion) || errors.Is(err, issues.ErrTransferred) {
		err = errString(capitalize(err.Error()) + ".")
	}
	if err != nil {
		s.finish(w, r, base, comErr(err), "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.issue.to_discussion", ResourceKind: "issue", IP: clientIP(r),
		ResourceID: ref.Org.Slug + "/" + ref.Project.Slug + "#" + strconv.Itoa(i.Number),
		Detail:     map[string]any{"discusion": n}}.By(authz.ActorOf(u)))
	s.conv.NoticeDiscussionTopics(ctx, discussionSubject(ref, n), actor) // es una discusión nueva de su categoría
	s.finish(w, r, base, nil, "Convertido en la discusión #"+strconv.Itoa(int(n))+". El issue quedó cerrado.")
}

// undoIssueToDiscussion deshace «Convertir en discusión», con confirmación.
func (s *Server) undoIssueToDiscussion(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	if !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	i, ok := s.issueOf(w, r, ref)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := issueBase(ref, i.Number)
	if r.PostFormValue("confirmar") != "si" {
		s.finish(w, r, base, errString("Marca la casilla para confirmar."), "")
		return
	}
	d, _, err := s.issues.UndoDiscussion(ctx, convProject(ref), i.Number, convActor(u))
	if errors.Is(err, issues.ErrNotConverted) || errors.Is(err, issues.ErrTransferred) {
		err = errString(capitalize(err.Error()) + ".")
	}
	if err != nil {
		s.finish(w, r, base, err, "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.issue.undo_discussion", ResourceKind: "issue", IP: clientIP(r),
		ResourceID: ref.Org.Slug + "/" + ref.Project.Slug + "#" + strconv.Itoa(i.Number),
		Detail:     map[string]any{"discusion": d}}.By(authz.ActorOf(u)))
	s.finish(w, r, base, nil, "Conversión deshecha. La discusión #"+strconv.Itoa(int(d))+" sigue con sus comentarios.")
}

// hideDiscussionCopy oculta la descripción de la discusión nacida del issue de c, que lleva copiado su texto. Devuelve su
// número, 0 si no hay ninguna.
func (s *Server) hideDiscussionCopy(ctx context.Context, c store.ConvComment, by store.User, reason string, record hideRecord) (int32, error) {
	n, err := strconv.ParseInt(c.SubjectKey, 10, 32)
	if err != nil {
		return 0, err
	}
	d, _, err := conv.IssueDiscussions(ctx, s.q, c.ProjectID, int32(n))
	if err != nil || d == nil {
		return 0, err
	}
	sub := conv.Subject{Project: conv.Project{ID: d.ProjectID}, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	id, err := s.conv.EnsureDescriptionID(ctx, sub)
	if err != nil {
		return 0, err
	}
	_, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
	if err == nil && changed {
		record("moderation.comment.hide", "comment", id.String(), map[string]any{"motivo": reason, "sujeto": sub.Kind + ":" + sub.Key})
	}
	return d.Number, err
}

// loadDiscussionMoves completa la vista de una discusión con el issue del que salió y las categorías a las que puede pasar.
func (s *Server) loadDiscussionMoves(ctx context.Context, vm *DiscussionVM) error {
	if vm.D.FromIssue != nil {
		vm.FromIssue = int(*vm.D.FromIssue)
		if !vm.Ref.Project.IssuesOff {
			vm.FromIssueHref = issueBase(vm.Ref, vm.FromIssue)
		}
	}
	if !vm.CanModerate {
		return nil
	}
	cats, err := s.com.Categories(ctx, vm.Ref.Project.ID)
	if err != nil {
		return err
	}
	for _, c := range cats {
		if c.Archived || c.ID == vm.D.CategoryID {
			continue
		}
		vm.MoveTo = append(vm.MoveTo, CatVM{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind})
	}
	return nil
}

// maintains dice si la cuenta id mantiene el proyecto.
func (s *Server) maintains(ctx context.Context, ref ProjectRef, id *uuid.UUID) bool {
	if id == nil {
		return false
	}
	a, err := s.q.GetUser(ctx, *id)
	return err == nil && s.canModerate(ctx, &a, ref)
}

func (s *Server) discussionRecategorize(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if r.PostFormValue("confirmar") != "si" {
		s.finish(w, r, base, errString("Marca la casilla para confirmar el cambio de categoría."), "")
		return
	}
	from, to, err := s.com.ChangeCategory(ctx, ref.Project.ID, d.Number, formVal(r, "categoria"), s.maintains(ctx, ref, d.AuthorID))
	if err != nil {
		s.finish(w, r, base, comErr(err), "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.discussion.category", ResourceKind: "discussion", ResourceID: discussionReportID(ref, d.Number), IP: clientIP(r),
		Detail: map[string]any{"de": from.Slug, "a": to.Slug}}.By(authz.ActorOf(u)))
	s.finish(w, r, base, nil, "La discusión pasó a «"+to.Name+"».")
}
