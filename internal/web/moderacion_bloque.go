package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Moderación en bloque (docs/COMUNIDAD-WEB.md «Cuando una cuenta inunda el proyecto»): ocultar de una vez lo que una cuenta y sus
// agentes escribieron en un proyecto, y restaurarlo. Nada se borra. Es de personas que mantienen, como el resto de la moderación.

// Lo más que se toca de una vez; si queda más, se dice y se repite.
const (
	bulkComments    = 200
	bulkDiscussions = 50
	bulkIssues      = 100
)

// bulkSpan es un plazo hacia atrás; D en cero es todo.
type bulkSpan struct {
	Key, Label string
	D          time.Duration
}

var bulkSpans = []bulkSpan{
	{"24h", "Las últimas 24 horas", 24 * time.Hour},
	{"7d", "Los últimos 7 días", 7 * 24 * time.Hour},
	{"30d", "Los últimos 30 días", 30 * 24 * time.Hour},
	{"todo", "Todo", 0},
}

// moderationBulkReasons son los motivos que sirven para una tanda («resuelto» no es de una oleada).
var moderationBulkReasons = []conv.Reason{{Key: "spam", Label: "Spam"}, {Key: "abuso", Label: "Abuso"}, {Key: "fuera-de-tema", Label: "Fuera de tema"}}

type bulkTarget struct {
	handle string
	ids    []uuid.UUID
	agents []string
}

type bulkCount struct {
	comments, discussions, issues int
	more                          bool
}

// bulkAccounts son la cuenta nombrada, la persona que responde por ella y todos sus agentes. No vale para uno mismo ni para quien
// tiene un rol en el proyecto: lo suyo se mira comentario a comentario.
func (s *Server) bulkAccounts(ctx context.Context, ref ProjectRef, by store.User, handle string) (bulkTarget, error) {
	var t bulkTarget
	target, err := s.userByHandle(ctx, strings.TrimPrefix(handle, "@"))
	if err != nil {
		return t, errString("No existe una cuenta con ese nombre.")
	}
	root := community.Root(target)
	if root == community.Root(by) {
		return t, errString("Esa cuenta es tuya.")
	}
	family, err := s.com.Family(ctx, root)
	if err != nil {
		return t, err
	}
	t.handle, t.agents = target.Handle, []string{}
	for _, u := range family {
		if member, maintainer := s.comAccess(ctx, u, ref.Project); member || maintainer {
			return t, errString("@" + u.Handle + " tiene un rol en el proyecto: modera lo suyo comentario a comentario, o quítale antes el acceso.")
		}
		t.ids = append(t.ids, u.ID)
		if u.Kind == "agent" {
			t.agents = append(t.agents, u.Handle)
		}
	}
	return t, nil
}

func (s *Server) moderateBulk(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	reason := formVal(r, "motivo")
	var span *bulkSpan
	for i := range bulkSpans {
		if bulkSpans[i].Key == formVal(r, "desde") {
			span = &bulkSpans[i]
		}
	}
	knownReason := false
	for _, x := range moderationBulkReasons {
		knownReason = knownReason || x.Key == reason
	}
	action := formVal(r, "accion")
	if span == nil || !knownReason || (action != "ocultar" && action != "restaurar") {
		s.finish(w, r, to, errString("No entendimos esa acción."), "")
		return
	}
	since := time.Unix(0, 0)
	if span.D > 0 {
		since = time.Now().Add(-span.D)
	}
	t, err := s.bulkAccounts(ctx, ref, *u, formVal(r, "cuenta"))
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	var n bulkCount
	if action == "ocultar" {
		n, err = s.bulkHide(r, ref, *u, t, since, reason, r.PostFormValue("cerrar") != "")
	} else {
		n, err = s.bulkShow(r, ref, *u, t, since, reason)
	}
	// Lo que alcanzó a cambiar queda anotado aunque algo fallara a medias.
	if n.comments+n.discussions+n.issues > 0 {
		verb := "hide"
		if action == "restaurar" {
			verb = "show"
		}
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.account." + verb, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"cuenta": t.handle, "motivo": reason, "desde": span.Key, "comentarios": n.comments, "discusiones": n.discussions, "issues": n.issues}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	msg := "Ocultamos " + strconv.Itoa(n.comments) + " textos y " + strconv.Itoa(n.discussions) + " discusiones de @" + t.handle + " y sus agentes"
	if n.issues > 0 {
		msg += ", y cerramos y bloqueamos " + strconv.Itoa(n.issues) + " issues (sus títulos siguen a la vista)"
	}
	msg += "." + sentStays
	if action == "restaurar" {
		msg = "Restauramos " + strconv.Itoa(n.comments) + " textos y " + strconv.Itoa(n.discussions) + " discusiones de @" + t.handle + ". Los issues cerrados se reabren desde cada uno."
	}
	if n.more {
		msg += " Queda más: repítelo para seguir."
	}
	s.finish(w, r, to, comErr(err), msg)
}

func (s *Server) bulkHide(r *http.Request, ref ProjectRef, by store.User, t bulkTarget, since time.Time, reason string, closeIssues bool) (n bulkCount, err error) {
	ctx := r.Context()
	from := pgtype.Timestamptz{Time: since, Valid: true}
	record := s.hideRecorder(r, &ref.Org.ID, by, nil)
	hide := func(id uuid.UUID) error {
		c, changed, err := s.conv.HideComment(ctx, id, conv.User(by.ID, by.Handle), reason)
		if errors.Is(err, conv.ErrNotFound) {
			return nil // desapareció mientras tanto
		}
		if err != nil || !changed {
			return err
		}
		n.comments++
		if reason == "spam" {
			s.markSpam(ctx, ref, c, by)
		}
		record("moderation.comment.hide", "comment", c.ID.String(), map[string]any{"motivo": reason, "sujeto": c.SubjectKind + ":" + c.SubjectKey})
		return nil
	}
	issueRows, err := s.q.ListIssuesOfAccounts(ctx, store.ListIssuesOfAccountsParams{ProjectID: ref.Project.ID, Since: from, Ids: t.ids, MaxRows: bulkIssues + 1})
	if err != nil {
		return n, err
	}
	if len(issueRows) > bulkIssues {
		issueRows, n.more = issueRows[:bulkIssues], true
	}
	// Las descripciones de sus issues nacen como comentario la primera vez que algo las pide: se piden para poder ocultarlas.
	for _, i := range issueRows {
		id, err := s.conv.EnsureDescriptionID(ctx, conv.Subject{Project: convProject(ref), Kind: "issue", Key: strconv.Itoa(int(i.Number))})
		if err != nil {
			return n, err
		}
		if err := hide(id); err != nil {
			return n, err
		}
	}
	ids, err := s.q.ListCommentsOfAccounts(ctx, store.ListCommentsOfAccountsParams{ProjectID: ref.Project.ID, Since: from, Ids: t.ids, Agents: t.agents, MaxRows: bulkComments + 1})
	if err != nil {
		return n, err
	}
	if len(ids) > bulkComments {
		ids, n.more = ids[:bulkComments], true
	}
	for _, id := range ids {
		if err := hide(id); err != nil {
			return n, err
		}
	}
	numbers, err := s.q.ListDiscussionNumbersOfAccounts(ctx, store.ListDiscussionNumbersOfAccountsParams{ProjectID: ref.Project.ID, Since: from, Ids: t.ids, Hidden: false, MaxRows: bulkDiscussions + 1})
	if err != nil {
		return n, err
	}
	if len(numbers) > bulkDiscussions {
		numbers, n.more = numbers[:bulkDiscussions], true
	}
	for _, num := range numbers {
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: ref.Project.ID, Number: num})
		if err != nil {
			return n, err
		}
		if _, _, err := s.hideDiscussion(ctx, d, by, reason, record); err != nil {
			return n, err
		}
		n.discussions++
	}
	if !closeIssues {
		return n, nil
	}
	for _, i := range issueRows {
		if i.State != "open" && i.Locked {
			continue
		}
		if i.State == "open" {
			if err := s.issues.Close(ctx, convProject(ref), int(i.Number), convActor(by), issues.NotPlanned, 0); err != nil {
				return n, err
			}
		}
		if !i.Locked {
			if err := s.issues.Lock(ctx, convProject(ref), int(i.Number), convActor(by), "ruido"); err != nil {
				return n, err
			}
		}
		n.issues++
	}
	return n, nil
}

// bulkShow restaura lo oculto con ese motivo y las discusiones que ocultó quien restaura.
func (s *Server) bulkShow(r *http.Request, ref ProjectRef, by store.User, t bulkTarget, since time.Time, reason string) (n bulkCount, err error) {
	ctx := r.Context()
	from := pgtype.Timestamptz{Time: since, Valid: true}
	ids, err := s.q.ListHiddenCommentsOfAccounts(ctx, store.ListHiddenCommentsOfAccountsParams{ProjectID: ref.Project.ID, Reason: reason, Since: from, Ids: t.ids, Agents: t.agents, MaxRows: bulkComments + 1})
	if err != nil {
		return n, err
	}
	if len(ids) > bulkComments {
		ids, n.more = ids[:bulkComments], true
	}
	for _, id := range ids {
		c, err := s.q.GetComment(ctx, id)
		if err != nil {
			return n, err
		}
		prev, err := s.conv.ShowComment(ctx, id, by.ID)
		if errors.Is(err, conv.ErrOwnRestore) || errors.Is(err, conv.ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		if prev == nil {
			continue
		}
		n.comments++
		if prev.Reason == "spam" {
			s.unmarkSpam(ctx, ref, c, by)
		}
	}
	numbers, err := s.q.ListDiscussionNumbersOfAccounts(ctx, store.ListDiscussionNumbersOfAccountsParams{ProjectID: ref.Project.ID, Since: from, Ids: t.ids, Hidden: true, MaxRows: bulkDiscussions + 1})
	if err != nil {
		return n, err
	}
	if len(numbers) > bulkDiscussions {
		numbers, n.more = numbers[:bulkDiscussions], true
	}
	for _, num := range numbers {
		d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: ref.Project.ID, Number: num})
		if err != nil {
			return n, err
		}
		if d.HiddenBy == nil || *d.HiddenBy != by.ID {
			continue // la ocultó otra persona, o por otra cosa
		}
		ok, err := s.canShowDiscussion(ctx, ref, d, by.ID)
		if err != nil {
			return n, err
		}
		if !ok {
			continue
		}
		if err := s.q.ShowDiscussion(ctx, store.ShowDiscussionParams{ProjectID: ref.Project.ID, Number: num}); err != nil {
			return n, err
		}
		n.discussions++
	}
	return n, nil
}
