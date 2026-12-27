package conv

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/db"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// CtxLine es una línea del contexto de un comentario por línea, tal como estaba en el diff cuando se escribió.
type CtxLine struct {
	Op   string `json:"op"` // " " contexto, "+" añadida, "-" quitada
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
	Sel  bool   `json:"sel,omitempty"` // una de las líneas comentadas
	// Cell es la celda o la fila comentada, en un comentario sobre una celda (celda.go).
	Cell int `json:"cell,omitempty"`
}

// Anchor ubica un comentario en el diff de un land: archivo, lado (`old` o `new`) y número de línea, con su contexto. Sobre un
// rango, Start es la primera línea y Line la última; 0 (o igual a Line), una sola. Line 0 es el archivo entero (FileAnchor).
type Anchor struct {
	Tx    uint64
	Path  string
	Side  string
	Start int
	Line  int
	Ctx   []CtxLine
}

// CommentInput es lo que hace falta para escribir un comentario.
type CommentInput struct {
	Body     string
	ThreadID *uuid.UUID // respuesta a un hilo; nil abre uno nuevo
	Anchor   *Anchor    // comentario por línea o sobre un archivo entero; solo al abrir un hilo
	// Pending deja el comentario como pendiente de una revisión por lotes (lote.go): solo su autor lo ve hasta PublishPending.
	// Solo vale para un hilo nuevo por línea de un land, escrito por una persona.
	Pending bool
}

// AddComment escribe un comentario (o una respuesta), registra sus referencias y avisa a quien se mencionó.
func (s *Service) AddComment(ctx context.Context, sub Subject, actor Actor, in CommentInput) (store.ConvComment, error) {
	if err := s.subjectOK(sub); err != nil {
		return store.ConvComment{}, err
	}
	if !actor.valid() {
		return store.ConvComment{}, errors.New("conv: falta quién comenta")
	}
	body, err := checkBody(in.Body)
	if err != nil {
		return store.ConvComment{}, err
	}
	if err := s.Writable(ctx, sub); err != nil {
		return store.ConvComment{}, err
	}
	body = s.pinLines(ctx, sub, body, "")
	if in.Pending && (sub.Kind != "land" && sub.Kind != "proposal" || actor.Kind != "user" || actor.UserID == nil || in.Anchor == nil || in.ThreadID != nil) {
		return store.ConvComment{}, ErrBadPending
	}
	// Primera contribución (retencion.go): el comentario espera en la cola y aquí no se escribe nada.
	if held, err := s.Holds(ctx, sub.Project, actor); err != nil {
		return store.ConvComment{}, err
	} else if held {
		if in.Pending {
			return store.ConvComment{}, ErrHeldReview
		}
		return store.ConvComment{}, s.holdComment(ctx, sub, actor, body, in)
	}
	var refs *reading
	if !in.Pending {
		if refs, err = read(ctx, body); err != nil {
			return store.ConvComment{}, err
		}
	}
	var out store.ConvComment
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		p := store.InsertCommentParams{
			ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Role: "comment",
			AuthorKind: actor.Kind, AuthorID: actor.UserID, AuthorName: actor.Name, Body: body,
		}
		var root *store.ConvComment
		if in.ThreadID != nil {
			r, err := q.GetComment(ctx, *in.ThreadID)
			if err != nil || r.ThreadID != nil || r.Role != "comment" || r.PendingBy != nil || r.ProjectID != sub.Project.ID || r.SubjectKind != sub.Kind || r.SubjectKey != sub.Key {
				return ErrBadThread
			}
			root = &r
			p.ThreadID = in.ThreadID
		} else if in.Anchor != nil {
			if err := setAnchor(&p, in.Anchor); err != nil {
				return err
			}
		}
		if in.Pending {
			p.PendingBy = actor.UserID
		}
		if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteComment, len(body)+len(p.AnchorCtx)); err != nil {
			return err
		}
		if err := s.repeatedIn(ctx, q, actor, sub.Project.ID, body); err != nil {
			return err
		}
		c, err := q.InsertComment(ctx, p)
		if err != nil {
			return err
		}
		out = c
		if err := s.MarkReleased(ctx, c.ID.String()); err != nil {
			return err
		}
		if in.Pending {
			// Un pendiente no avisa, no deja referencias ni suscribe a nadie: todo eso ocurre al enviar la revisión (lote.go).
			return nil
		}
		// Queda apuntado con el propio comentario: si el reparto no termina, lo retoma ResumeFollowNotices.
		if s.tellsFollowers(sub) {
			if err := q.MarkFollowPending(ctx, c.ID); err != nil {
				return err
			}
		}
		prev := map[string]bool{}
		if err := s.afterWrite(ctx, q, sub, c, actor, body, prev, refs); err != nil {
			return err
		}
		if actor.UserID != nil {
			if err := s.autoSubscribe(ctx, q, sub, *actor.UserID, ReasonComment); err != nil {
				return err
			}
		}
		if sub.Kind == "land" && actor.Kind == "agent" {
			if err := s.noticeConcerns(ctx, q, sub, c, actor, body); err != nil {
				return err
			}
		}
		if root == nil && sub.Kind == "issue" {
			return s.noticeAuthor(ctx, q, sub, c, actor, body, refs)
		}
		if root != nil && root.AuthorID != nil && (actor.UserID == nil || *root.AuthorID != *actor.UserID) && s.reads(ctx, *root.AuthorID, sub.Project.ID) {
			// Quien silenció el sujeto no recibe las respuestas (las menciones directas sí le llegan).
			if muted, err := s.isMuted(ctx, q, sub, *root.AuthorID); err != nil {
				return err
			} else if muted {
				return nil
			}
			// Como en noticeAuthor: si el texto ya la menciona basta con la mención, y quien bloqueó a esta cuenta no recibe
			// sus respuestas.
			u, err := q.GetUser(ctx, *root.AuthorID)
			if err != nil {
				return err
			}
			if mentioned, err := refs.set(body); err != nil {
				return err
			} else if mentioned[(md.Token{Kind: md.TokMention, Name: u.Handle}).Key()] {
				return nil
			}
			_, err = s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
				RecipientUserID: root.AuthorID, ProjectID: sub.Project.ID, Kind: "reply", SubjectKind: sub.Kind, SubjectKey: sub.Key,
				CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
			}})
			return err
		}
		return nil
	})
	if err == nil && !in.Pending {
		cid := out.ID
		s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: "comment", CommentID: &cid, Body: body})
		if s.tellsFollowers(sub) {
			s.noticeDiscussionFollowers(ctx, sub, actor, out)
		}
	}
	return out, err
}

// holdComment comprueba lo que comprobaría la publicación (el hilo, la línea) y deja el comentario en la cola.
func (s *Service) holdComment(ctx context.Context, sub Subject, actor Actor, body string, in CommentInput) error {
	if in.ThreadID != nil {
		r, err := s.q.GetComment(ctx, *in.ThreadID)
		if err != nil || r.ThreadID != nil || r.Role != "comment" || r.PendingBy != nil || r.ProjectID != sub.Project.ID || r.SubjectKind != sub.Kind || r.SubjectKey != sub.Key {
			return ErrBadThread
		}
	} else if in.Anchor != nil {
		if err := setAnchor(&store.InsertCommentParams{}, in.Anchor); err != nil {
			return err
		}
	}
	h := Held{Kind: HeldKindComment, SubjectKind: sub.Kind, SubjectKey: sub.Key, Body: body, Extra: HeldExtra{Thread: in.ThreadID}}
	if in.Anchor != nil && in.ThreadID == nil {
		a := *in.Anchor
		a.Ctx = clipContext(a.Ctx)
		h.Extra.Anchor = &a
	}
	return s.Hold(ctx, sub.Project, actor, h)
}

// ErrNotInChange: se quiso comentar entero un archivo que el cambio no toca.
var ErrNotInChange error = rangeError{textos.IssuesDConvNoCambia}

// FileAnchor ancla un comentario a un archivo entero: sin línea ni contexto. Se guarda con anchor_line 0 (la columna no
// admite nulo junto a anchor_path) y del lado nuevo, así que entra en los hilos del diff como los de línea. Quien llama
// comprueba que el archivo esté en el cambio.
func FileAnchor(tx uint64, path string) *Anchor { return &Anchor{Tx: tx, Path: path, Side: "new"} }

// setAnchor deja en p la línea, el rango o el archivo que se comenta.
func setAnchor(p *store.InsertCommentParams, a *Anchor) error {
	if a.Path == "" || a.Line < 0 || (a.Side != "old" && a.Side != "new") || (a.Line == 0 && len(a.Ctx) > 0) {
		return ErrBadAnchor
	}
	start, err := RangeStart(a.Start, a.Line)
	if err != nil {
		return err
	}
	if start > 0 {
		p.AnchorStart = ptr(int32(start))
	}
	ctxJSON, _ := json.Marshal(clipContext(a.Ctx))
	p.AnchorTx, p.AnchorPath, p.AnchorSide, p.AnchorLine, p.AnchorCtx = ptr(int64(a.Tx)), &a.Path, &a.Side, ptr(int32(a.Line)), ctxJSON
	return nil
}

// maxContextLine es lo que se guarda de cada línea de alrededor de la comentada: un archivo de una sola línea de 1 MiB no deja
// megas en cada comentario. La comentada se guarda hasta MaxBody, porque las sugerencias comparan con ella.
const maxContextLine = 500

func clipContext(lines []CtxLine) []CtxLine {
	out := make([]CtxLine, len(lines))
	for i, l := range lines {
		most := maxContextLine
		if l.Sel {
			most = MaxBody
		}
		if len(l.Text) > most {
			l.Text = strings.ToValidUTF8(l.Text[:most], "")
		}
		out[i] = l
	}
	return out
}

// noticeConcerns avisa de lo que un agente contesta en un cambio a quien puso cada reparo que sigue abierto y no es suyo: el
// agente no puede cerrarlo (review.Resolve) y así quien lo puso se entera para hacerlo. De un agente se enteran él, por su
// nombre, y quien responde por él. Quien ya recibió aviso de este comentario no recibe otro.
func (s *Service) noticeConcerns(ctx context.Context, q *store.Queries, sub Subject, c store.ConvComment, actor Actor, body string) error {
	tx, err := strconv.ParseInt(sub.Key, 10, 64)
	if err != nil {
		return ErrBadSubject
	}
	rows, err := q.ListReviews(ctx, store.ListReviewsParams{ProjectID: sub.Project.ID, Tx: tx})
	if err != nil {
		return err
	}
	send := func(user *uuid.UUID, agent *string) error {
		if user != nil {
			if actor.UserID != nil && *actor.UserID == *user || !s.reads(ctx, *user, sub.Project.ID) {
				return nil
			}
			if muted, err := s.isMuted(ctx, q, sub, *user); err != nil || muted {
				return err
			}
		}
		_, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
			RecipientUserID: user, RecipientAgent: agent, ProjectID: sub.Project.ID, Kind: "reply", SubjectKind: sub.Kind, SubjectKey: sub.Key,
			CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
		}})
		return err
	}
	for _, r := range rows {
		if r.State != "concern" || r.ResolvedAt.Valid || r.ReviewerID != nil && actor.UserID != nil && *r.ReviewerID == *actor.UserID {
			continue
		}
		if r.ReviewerKind != "agent" {
			if r.ReviewerID != nil {
				if err := send(r.ReviewerID, nil); err != nil {
					return err
				}
			}
			continue
		}
		if name := r.ReviewerName; name != actor.Name {
			if err := send(nil, &name); err != nil {
				return err
			}
		}
		if r.ReviewerID == nil {
			continue
		}
		u, err := q.GetUser(ctx, *r.ReviewerID)
		if err != nil {
			return err
		}
		if u.ResponsibleUserID != nil {
			if err := send(u.ResponsibleUserID, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// noticeAuthor avisa a quien abrió un issue de un comentario nuevo que no va en un hilo: es una respuesta a lo suyo. Si el
// texto ya le menciona, basta con la mención.
func (s *Service) noticeAuthor(ctx context.Context, q *store.Queries, sub Subject, c store.ConvComment, actor Actor, body string, refs *reading) error {
	ids, err := q.SubjectAuthors(ctx, store.SubjectAuthorsParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	mentioned, err := refs.set(body)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if actor.UserID != nil && *actor.UserID == id || !s.reads(ctx, id, sub.Project.ID) {
			continue
		}
		u, err := q.GetUser(ctx, id)
		if err != nil {
			return err
		}
		if mentioned[(md.Token{Kind: md.TokMention, Name: u.Handle}).Key()] {
			continue
		}
		to := id
		if _, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
			RecipientUserID: &to, ProjectID: sub.Project.ID, Kind: "reply", SubjectKind: sub.Kind, SubjectKey: sub.Key,
			CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
		}}); err != nil {
			return err
		}
	}
	return nil
}

// EditComment cambia el texto de un comentario o de la descripción y guarda el texto anterior en el historial.
func (s *Service) EditComment(ctx context.Context, id uuid.UUID, actor Actor, body string) (store.ConvComment, error) {
	body, err := checkBody(body)
	if err != nil {
		return store.ConvComment{}, err
	}
	before, err := s.q.GetComment(ctx, id)
	if err != nil {
		before = store.ConvComment{} // la transacción dirá que no está
	} else {
		sub := Subject{Project: Project{ID: before.ProjectID}, Kind: before.SubjectKind, Key: before.SubjectKey}
		if err := s.guard(ctx, sub, actor, before.Role != "comment"); err != nil {
			return store.ConvComment{}, err
		}
		if body != before.Body && !before.DeletedAt.Valid && pendingVisible(before, actor) {
			body = s.pinLines(ctx, sub, body, before.Body)
		}
	}
	refs, err := read(ctx, body)
	if err == nil {
		err = refs.before(before.Body)
	}
	if err != nil {
		return store.ConvComment{}, err
	}
	var out store.ConvComment
	changed := false
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// Con WithBase la fila queda bloqueada: de dos que guardan a la vez sobre la misma revisión, la segunda la ve cambiada.
		get := q.GetComment
		rev, based := ctx.Value(baseKey{}).(int)
		if based {
			get = q.LockComment
		}
		old, err := get(ctx, id)
		if err != nil || old.DeletedAt.Valid || !pendingVisible(old, actor) {
			return ErrNotFound
		}
		if err := s.Writable(ctx, subjectOf(old)); err != nil {
			return err
		}
		if based && int(old.Rev) != rev && old.Body != body {
			return ErrStale
		}
		out, err = s.applyEdit(ctx, q, old, actor, body, refs)
		changed = old.Body != body
		return err
	})
	if err == nil && changed {
		s.tellTouched(ctx, out, actor, OccurredCommentEdited)
	}
	return out, err
}

// OccurredCommentEdited y OccurredCommentDeleted son lo que el gancho oye de un comentario ya publicado que cambia o se borra.
const (
	OccurredCommentEdited  = "comment_edited"
	OccurredCommentDeleted = "comment_deleted"
)

// tellTouched lo cuenta al gancho, ya guardado y sin el texto. La descripción, las revisiones y los borradores no son
// comentarios.
func (s *Service) tellTouched(ctx context.Context, c store.ConvComment, actor Actor, kind string) {
	if c.Role != "comment" || c.PendingBy != nil {
		return
	}
	id := c.ID
	s.occurred(context.WithoutCancel(ctx), Occurrence{Subject: subjectOf(c), Actor: actor, Kind: kind, CommentID: &id})
}

// applyEdit guarda el texto anterior en el historial, pone el nuevo y avisa de lo que cambió. Es la parte común de
// EditComment y ToggleTask; body ya está validado.
func (s *Service) applyEdit(ctx context.Context, q *store.Queries, old store.ConvComment, actor Actor, body string, refs *reading) (store.ConvComment, error) {
	if old.Body == body {
		return old, nil
	}
	if err := s.ChargeIn(ctx, q, actor, old.ProjectID, WriteComment, len(body)); err != nil {
		return old, err
	}
	if err := s.repeatedIn(ctx, q, actor, old.ProjectID, body); err != nil {
		return old, err
	}
	pending := old.PendingBy != nil // un borrador no deja historial ni avisa: nadie lo ha visto todavía
	if !pending {
		if err := s.keepVersion(ctx, q, old, actor, body); err != nil {
			return old, err
		}
	}
	c, err := q.UpdateCommentBody(ctx, store.UpdateCommentBodyParams{ID: old.ID, Body: body})
	if err != nil {
		return old, err
	}
	if pending {
		return c, nil
	}
	sub, err := s.subjectFor(ctx, q, c)
	if err != nil {
		return c, err
	}
	prev, err := refs.set(old.Body)
	if err != nil {
		return c, err
	}
	return c, s.afterWrite(ctx, q, sub, c, actor, body, prev, refs)
}

// ToggleTask alterna la casilla número n (desde 1, en orden de aparición) del texto de un comentario o de la
// descripción y lo guarda como cualquier edición, con su historial. rev es la revisión del texto que la persona estaba
// viendo: si ya cambió, devuelve ErrStale y no toca nada (así un clic sobre una página vieja no marca otra casilla).
// Devuelve el comentario ya guardado.
func (s *Service) ToggleTask(ctx context.Context, id uuid.UUID, actor Actor, n, rev int) (store.ConvComment, error) {
	// La casilla se cambia y se lee antes de abrir la transacción; dentro, la misma revisión asegura que el texto es ese.
	var body string
	var refs *reading
	var bad error
	before, err := s.q.GetComment(ctx, id)
	if err == nil {
		if err := s.guard(ctx, Subject{Project: Project{ID: before.ProjectID}, Kind: before.SubjectKind, Key: before.SubjectKey}, actor, before.Role != "comment"); err != nil {
			return store.ConvComment{}, err
		}
	}
	if err == nil && int(before.Rev) == rev && before.Body != "" {
		if body, bad = md.ToggleTask(ctx, before.Body, n); errors.Is(bad, md.ErrUnavailable) {
			return store.ConvComment{}, bad
		}
		if bad == nil {
			if refs, err = read(ctx, before.Body, body); err != nil {
				return store.ConvComment{}, err
			}
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.ConvComment{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	outside := ctx // el gancho corre ya sin la transacción
	ctx, end := db.WithTx(ctx, tx)
	defer end()
	// Dos clics a la vez sobre el mismo texto se atienden uno tras otro: el segundo ve la revisión nueva.
	if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended($1, 0))", "tarea:"+id.String()); err != nil {
		return store.ConvComment{}, err
	}
	q := store.New(tx)
	if err := guarded(ctx, q); err != nil {
		return store.ConvComment{}, err
	}
	old, err := q.GetComment(ctx, id)
	if err != nil || old.DeletedAt.Valid || old.Body == "" || !pendingVisible(old, actor) {
		return store.ConvComment{}, ErrNotFound
	}
	if err := s.Writable(ctx, subjectOf(old)); err != nil {
		return store.ConvComment{}, err
	}
	if int(old.Rev) != rev {
		return old, ErrStale
	}
	if bad != nil || refs == nil {
		return old, ErrBadTask
	}
	out, err := s.applyEdit(ctx, q, old, actor, body, refs)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	s.tellTouched(outside, out, actor, OccurredCommentEdited)
	return out, nil
}

// DeleteComment borra un comentario sin perder su historial: queda marcado y su texto en el historial.
func (s *Service) DeleteComment(ctx context.Context, id uuid.UUID, actor Actor) error {
	// Se anota si lo borra quien lo escribió (ver Wrote: se pregunta antes de abrir la transacción). Si no, es de moderación y
	// quien lo escribió no lo puede eliminar.
	byAuthor := false
	if actor.UserID != nil {
		seen, err := s.q.GetComment(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if err := s.checkReadOnly(ctx, subjectOf(seen)); err != nil {
			return err
		}
		if byAuthor, _, err = s.writerOf(ctx, seen, *actor.UserID); err != nil {
			return err
		}
	}
	var gone store.ConvComment // lo borrado que ya se había visto
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// La fila queda bloqueada: dos borrados a la vez se atienden uno tras otro y el segundo ya no la encuentra. La cuota se
		// devuelve una sola vez, por lo que de verdad se borró.
		old, err := q.LockComment(ctx, id)
		if err != nil || old.DeletedAt.Valid || old.Role != "comment" || !pendingVisible(old, actor) {
			return ErrNotFound
		}
		if old.PendingBy != nil { // un borrador que nadie vio se borra del todo
			n, err := q.DeletePendingComment(ctx, store.DeletePendingCommentParams{ID: id, PendingBy: old.PendingBy})
			if err != nil {
				return err
			}
			if n != 1 {
				return ErrNotFound
			}
			return s.releaseComment(ctx, q, old)
		}
		if !s.PurgeEnabled {
			if err := s.releaseComment(ctx, q, old); err != nil { // antes de guardar la copia del borrado, que no sumó nada
				return err
			}
		} else if old.AuthorID != nil {
			// Sigue contando hasta que se elimine (Purge): se apunta lo que habrá que devolver.
			n, err := heldBytes(ctx, q, old)
			if err != nil {
				return err
			}
			held := int32(n)
			if err := q.SetHeldBytes(ctx, store.SetHeldBytesParams{ID: old.ID, HeldBytes: &held}); err != nil {
				return err
			}
		}
		if err := retire(ctx, q, old, actor); err != nil {
			return err
		}
		gone = old
		return q.SetDeletedByAuthor(ctx, store.SetDeletedByAuthorParams{ID: old.ID, ByAuthor: byAuthor})
	})
	if err == nil {
		s.tellTouched(ctx, gone, actor, OccurredCommentDeleted)
	}
	return err
}

// retire marca como borrado un texto ya bloqueado: guarda la copia en el historial y suelta sus referencias. La cuota la ajusta
// quien llama.
func retire(ctx context.Context, q *store.Queries, old store.ConvComment, actor Actor) error {
	if err := q.AddRevision(ctx, store.AddRevisionParams{CommentID: old.ID, Rev: old.Rev, Body: old.Body, Action: "delete", ByName: actor.Name, ByID: actor.UserID}); err != nil {
		return err
	}
	if _, err := q.SoftDeleteComment(ctx, store.SoftDeleteCommentParams{ID: old.ID, DeletedBy: &actor.Name}); err != nil {
		return err
	}
	return q.DeleteRefsOfComment(ctx, &old.ID)
}

// RetireMoved borra, dentro de la transacción de q, el original de un comentario o descripción que se acaba de copiar a otro
// proyecto (to, en la fila copy) con copied bytes: así, lo que se borre u oculte en la copia no sigue a la vista en el origen. Lo que contaba se
// muda con él. No avisa a nadie. old viene bloqueado (LockComment) y sin borrar.
func (s *Service) RetireMoved(ctx context.Context, q *store.Queries, old store.ConvComment, actor Actor, to, copy uuid.UUID, copied int) error {
	if old.AuthorID != nil && s.Meter != nil {
		held, err := heldBytes(ctx, q, old)
		if err != nil {
			return err
		}
		if err := s.Meter.Move(ctx, q, old.ProjectID, to, *old.AuthorID, held, copied); err != nil {
			return err
		}
	}
	if err := retire(ctx, q, old, actor); err != nil {
		return err
	}
	return q.SetMovedTo(ctx, store.SetMovedToParams{ID: old.ID, MovedTo: copy})
}

// SetResolved marca un hilo como resuelto (o lo reabre). Un agente solo el que abrió él (ErrNotYourThread), tampoco con
// WithModerator: con «exigir conversaciones resueltas», cerrar lo que señaló otro sería quitarse de en medio la revisión de su
// propio cambio. Es el único sitio que escribe resolved_at: la regla vale para todas las rutas.
func (s *Service) SetResolved(ctx context.Context, threadID uuid.UUID, resolved bool, actor Actor) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		c, err := q.GetComment(ctx, threadID)
		if err != nil || c.ThreadID != nil || c.Role != "comment" || c.PendingBy != nil {
			return ErrNotFound
		}
		if actor.Kind == "agent" && (actor.UserID == nil || c.AuthorID == nil || *c.AuthorID != *actor.UserID) {
			return ErrNotYourThread
		}
		if err := s.Writable(ctx, subjectOf(c)); err != nil {
			return err
		}
		if err := q.SetThreadResolved(ctx, store.SetThreadResolvedParams{ID: threadID, Column2: resolved, Column3: actor.Name}); err != nil {
			return err
		}
		kind := "thread_reopened"
		if resolved {
			kind = "thread_resolved"
		}
		return s.event(ctx, q, Subject{Project: Project{ID: c.ProjectID}, Kind: c.SubjectKind, Key: c.SubjectKey}, actor, kind, map[string]any{"comment": threadID.String(), "path": deref(c.AnchorPath)})
	})
}

type baseKey struct{}

// WithBase ata a SetDescription y EditComment la revisión del texto que la persona tenía delante (0: no había ninguno). Si el
// texto cambió desde entonces, devuelven ErrStale y no tocan nada.
func WithBase(ctx context.Context, rev int) context.Context {
	return context.WithValue(ctx, baseKey{}, rev)
}

type seenKey struct{}

// WithSeenText es WithBase para quien guardó el texto que había y no su revisión: si SetDescription encuentra otro, devuelve
// ErrStale y no toca nada.
func WithSeenText(ctx context.Context, body string) context.Context {
	return context.WithValue(ctx, seenKey{}, body)
}

// SetDescription escribe (o reescribe) la descripción larga del sujeto. Un texto vacío la deja en blanco.
func (s *Service) SetDescription(ctx context.Context, sub Subject, actor Actor, body string) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	body = trimBody(body)
	if len(body) > MaxBody {
		return ErrTooLong
	}
	before, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if body != before { // guardar lo que ya dice no reescribe nada
		if err := s.guard(ctx, sub, actor, true); err != nil {
			return err
		}
		body = s.pinLines(ctx, sub, body, before)
	}
	refs, err := read(ctx, body)
	if err == nil {
		err = refs.before(before)
	}
	if err != nil {
		return err
	}
	if err := s.Writable(ctx, sub); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		if d.DeletedAt.Valid {
			return ErrNotFound // se fue con su issue a otro proyecto
		}
		if d.Body == body {
			return nil
		}
		// La fila queda bloqueada desde EnsureDescription: la revisión no cambia hasta confirmar. Con base 0 solo estorba que
		// ya haya texto (una reacción crea la fila en blanco).
		if rev, ok := ctx.Value(baseKey{}).(int); ok && int(d.Rev) != rev && (rev != 0 || d.Body != "") {
			return ErrStale
		}
		if seen, ok := ctx.Value(seenKey{}).(string); ok && d.Body != seen {
			return ErrStale
		}
		if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteComment, len(body)); err != nil {
			return err
		}
		if d.Body != "" {
			if err := s.keepVersion(ctx, q, d, actor, body); err != nil {
				return err
			}
		}
		d2, err := q.UpdateDescription(ctx, store.UpdateDescriptionParams{ID: d.ID, Body: body, AuthorKind: actor.Kind, AuthorID: actor.UserID, AuthorName: actor.Name})
		if err != nil {
			return err
		}
		if err := s.event(ctx, q, sub, actor, "described", map[string]any{"first": d.Body == ""}); err != nil {
			return err
		}
		prev, err := refs.set(d.Body)
		if err != nil {
			return err
		}
		return s.afterWrite(ctx, q, sub, d2, actor, body, prev, refs)
	})
}

// ToggleReaction pone o quita la reacción de una persona. Devuelve si quedó puesta. En una conversación bloqueada solo se puede
// quitar la propia (ErrLocked al poner), salvo que el contexto traiga WithModerator.
func (s *Service) ToggleReaction(ctx context.Context, commentID, userID uuid.UUID, emoji string) (bool, error) {
	if !validEmoji(emoji) {
		return false, ErrBadEmoji
	}
	c, err := s.q.GetComment(ctx, commentID)
	if err != nil || c.DeletedAt.Valid || c.PendingBy != nil {
		return false, ErrNotFound
	}
	if err := s.visibleToReact(ctx, commentID); err != nil {
		return false, err
	}
	n, err := s.q.RemoveReaction(ctx, store.RemoveReactionParams{CommentID: commentID, UserID: userID, Emoji: emoji})
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if err := s.reactable(ctx, c); err != nil {
		return false, err
	}
	_, err = s.q.AddReaction(ctx, store.AddReactionParams{CommentID: commentID, UserID: userID, Emoji: emoji})
	return err == nil, err
}

// EnsureDescriptionID devuelve el id de la «descripción» del sujeto (se crea en blanco si no existe): es a lo que se
// cuelgan las reacciones al objeto en sí.
func (s *Service) EnsureDescriptionID(ctx context.Context, sub Subject) (uuid.UUID, error) {
	if err := s.subjectOK(sub); err != nil {
		return uuid.Nil, err
	}
	d, err := s.q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	return d.ID, err
}

// RecordEvent añade una entrada a la línea de tiempo del sujeto (etiquetas, revisión, etc.).
func (s *Service) RecordEvent(ctx context.Context, sub Subject, actor Actor, kind string, data map[string]any) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	if err := s.event(ctx, s.q, sub, actor, kind, data); err != nil {
		return err
	}
	s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: kind, Data: data})
	return nil
}

// LabelChange hace change y, si cambió alguna fila, deja su entrada en la línea de tiempo y la cuenta en el cupo de actor,
// todo en una transacción. Devuelve si cambió algo.
func (s *Service) LabelChange(ctx context.Context, sub Subject, actor Actor, kind string, data map[string]any, change func(ctx context.Context, q *store.Queries) (int64, error)) (bool, error) {
	if err := s.subjectOK(sub); err != nil {
		return false, err
	}
	changed := false
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := change(ctx, q)
		if err != nil || n == 0 {
			return err
		}
		changed = true
		if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteLabel, 0); err != nil {
			return err
		}
		undone, err := undoLabel(ctx, q, sub, actor, kind, data)
		if err != nil || undone {
			return err
		}
		return s.event(ctx, q, sub, actor, kind, data)
	})
	if err != nil || !changed {
		return false, err
	}
	s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: kind, Data: data})
	return true, nil
}

// toggleWindow es hasta cuándo poner y quitar la misma etiqueta se anulan en la línea de tiempo.
const toggleWindow = 10 * time.Minute

// undoLabel quita la última entrada del sujeto si es de actor, es justo lo contrario de esto y nadie comentó después:
// alternar una etiqueta no alarga la línea de tiempo. Los webhooks sí reciben cada cambio.
func undoLabel(ctx context.Context, q *store.Queries, sub Subject, actor Actor, kind string, data map[string]any) (bool, error) {
	last, err := q.LastSubjectEvent(ctx, store.LastSubjectEventParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !cancels(last, actor, kind, data, time.Now()) {
		return false, nil
	}
	return true, q.DeleteConvEvent(ctx, last.ID)
}

func cancels(last store.ConvEvent, actor Actor, kind string, data map[string]any, now time.Time) bool {
	opposite := map[string]string{"labeled": "unlabeled", "unlabeled": "labeled"}[kind]
	if opposite == "" || last.Kind != opposite || last.ActorKind != actor.Kind || last.ActorName != actor.Name || now.Sub(last.CreatedAt.Time) > toggleWindow {
		return false
	}
	var before map[string]any
	return json.Unmarshal(last.Data, &before) == nil && before["label"] == data["label"]
}

// RecordEventIn es RecordEvent dentro de la transacción de q, para el cambio que no puede quedar sin su entrada. notify avisa
// a quien escucha (SetHook): se llama después de confirmar.
func (s *Service) RecordEventIn(ctx context.Context, q store.Querier, sub Subject, actor Actor, kind string, data map[string]any) (notify func(context.Context), err error) {
	return s.RecordPaidEventIn(ctx, q, sub, actor, kind, data, nil)
}

// RecordPaidEventIn es RecordEventIn de una entrada cuyo texto se cobró a la cuota de chargedTo (nil: a nadie): al eliminar el
// texto se le devuelve a esa cuenta.
func (s *Service) RecordPaidEventIn(ctx context.Context, q store.Querier, sub Subject, actor Actor, kind string, data map[string]any, chargedTo *uuid.UUID) (notify func(context.Context), err error) {
	if err := s.subjectOK(sub); err != nil {
		return nil, err
	}
	if err := s.insertEvent(ctx, q, sub, actor, kind, data, chargedTo); err != nil {
		return nil, err
	}
	return func(ctx context.Context) {
		s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: kind, Data: data})
	}, nil
}

func (s *Service) event(ctx context.Context, q store.Querier, sub Subject, actor Actor, kind string, data map[string]any) error {
	return s.insertEvent(ctx, q, sub, actor, kind, data, nil)
}

func (s *Service) insertEvent(ctx context.Context, q store.Querier, sub Subject, actor Actor, kind string, data map[string]any, chargedTo *uuid.UUID) error {
	if data == nil {
		data = map[string]any{}
	}
	b, _ := json.Marshal(data)
	_, err := q.InsertEvent(ctx, store.InsertEventParams{
		ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Kind: kind, ActorKind: actor.Kind, ActorName: actor.Name, Data: b,
		ChargedTo: chargedTo,
	})
	return err
}

// Notify avisa a una persona de algo que pasó en un sujeto (lo usa la revisión: «con reparos» avisa al autor).
func (s *Service) Notify(ctx context.Context, sub Subject, userID *uuid.UUID, agent string, kind string, from Actor, excerpt string) error {
	if userID == nil && agent == "" || userID != nil && !s.reads(ctx, *userID, sub.Project.ID) {
		return nil
	}
	// Quien silenció a un agente tampoco recibe sus revisiones. Las menciones, las peticiones de revisión y las respuestas a
	// lo suyo llegan igual.
	if userID != nil && from.Kind == "agent" && (kind == "review" || kind == "review_ok") {
		if muted, err := s.q.IsAgentMuted(ctx, store.IsAgentMutedParams{UserID: *userID, Agent: from.Name}); err != nil || muted {
			return err
		}
	}
	p := store.InsertNoticeParams{RecipientUserID: userID, ProjectID: sub.Project.ID, Kind: kind, SubjectKind: sub.Kind, SubjectKey: sub.Key, FromName: from.Name, Excerpt: md.Excerpt(excerpt, 160)}
	if userID == nil {
		p.RecipientAgent = &agent
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		_, err := s.notice(ctx, q, from, outgoing{InsertNoticeParams: p})
		return err
	})
}

// NotifyReviewRequest es Notify de una solicitud de revisión del cambio de sub.
func (s *Service) NotifyReviewRequest(ctx context.Context, sub Subject, userID *uuid.UUID, agent string, from Actor, excerpt string, request uuid.UUID) error {
	n := outgoing{request: &request, InsertNoticeParams: store.InsertNoticeParams{RecipientUserID: userID, ProjectID: sub.Project.ID,
		Kind: "review_request", SubjectKind: sub.Kind, SubjectKey: sub.Key, FromName: from.Name, Excerpt: md.Excerpt(excerpt, 160)}}
	if userID == nil {
		n.RecipientAgent = &agent
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		_, err := s.notice(ctx, q, from, n)
		return err
	})
}

// SyncSourceRefs registra las referencias de un texto que no es un comentario de jighub, como el motivo y las notas
// de un land que escribió el agente. Es idempotente: las citas que siguen en el texto se quedan como estaban (ni se vuelven
// a avisar ni vuelven a contar en los topes) y las que ya no están se quitan.
func (s *Service) SyncSourceRefs(ctx context.Context, sub Subject, text string) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	toks, err := md.Tokens(ctx, []byte(text))
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		had, err := q.ListRefTargetsOfSource(ctx, store.ListRefTargetsOfSourceParams{ProjectID: sub.Project.ID, SourceKind: sub.Kind, SourceKey: sub.Key})
		if err != nil {
			return err
		}
		kept, seen := map[refTarget]bool{}, map[refTarget]bool{}
		for _, h := range had {
			kept[refTarget{h.TargetProjectID, h.TargetKind, h.TargetKey}] = true
		}
		var news []foreignRef
		if err := s.storeRefs(ctx, q, sub, nil, nil, toks, kept, seen, &news); err != nil {
			return err
		}
		for t := range kept {
			if seen[t] {
				continue
			}
			if err := q.DeleteRefOfSource(ctx, store.DeleteRefOfSourceParams{ProjectID: sub.Project.ID, SourceKind: sub.Kind, SourceKey: sub.Key,
				TargetProjectID: t.project, TargetKind: t.kind, TargetKey: t.key}); err != nil {
				return err
			}
		}
		s.cited(ctx, sub, Actor{}, nil, news)
		return nil
	})
}

// subjectFor reconstruye el sujeto de un comentario ya guardado (con la organización, que hace falta para `proyecto@N`).
func (s *Service) subjectFor(ctx context.Context, q store.Querier, c store.ConvComment) (Subject, error) {
	p, err := q.ProjectByID(ctx, c.ProjectID)
	if err != nil {
		return Subject{}, err
	}
	return Subject{Project: Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, Kind: c.SubjectKind, Key: c.SubjectKey}, nil
}

func trimBody(b string) string {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\n' || b[0] == '\r' || b[0] == '\t') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			continue
		}
		out = append(out, b[i])
	}
	return string(out)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// afterWrite recalcula las referencias del comentario y avisa de las menciones nuevas (las que no estaban en prev).
func (s *Service) afterWrite(ctx context.Context, q *store.Queries, sub Subject, c store.ConvComment, actor Actor, body string, prev map[string]bool, refs *reading) error {
	toks, err := refs.of(body) // antes de borrar nada
	if err != nil {
		return err
	}
	had, err := q.ListForeignRefTargetsOfComment(ctx, &c.ID)
	if err != nil {
		return err
	}
	kept := map[refTarget]bool{}
	for _, h := range had {
		kept[refTarget{h.TargetProjectID, h.TargetKind, h.TargetKey}] = true
	}
	if err := q.DeleteRefsOfComment(ctx, &c.ID); err != nil {
		return err
	}
	var news []foreignRef
	if err := s.storeRefs(ctx, q, sub, &c.ID, actor.UserID, toks, kept, nil, &news); err != nil {
		return err
	}
	s.cited(ctx, sub, actor, &c.ID, news)
	if err := attachImages(ctx, q, sub, c, actor, body); err != nil {
		return err
	}
	orgSlugs, err := teamOrg(ctx, q, sub, toks)
	if err != nil {
		return err
	}
	var handles []string
	for _, t := range toks {
		// `@org/equipo` de esta organización nombra al equipo, no a una cuenta o a un agente que se llame como ella.
		if t.Kind == md.TokMention && !t.Quoted && (t.Team == "" || !slices.Contains(orgSlugs, t.Name)) && !prev[t.Key()] {
			handles = append(handles, t.Name)
		}
	}
	if len(handles) == 0 {
		return s.mentionTeams(ctx, q, sub, c, actor, body, toks, prev)
	}
	users, err := antes.Users(ctx, q, handles) // un nombre de antes sigue avisando a su cuenta
	if err != nil {
		return err
	}
	isUser, told := map[string]bool{}, map[uuid.UUID]bool{}
	for _, h := range handles {
		u, ok := users[h]
		if !ok {
			continue
		}
		isUser[h] = true
		if actor.UserID != nil && *actor.UserID == u.ID || told[u.ID] {
			continue
		}
		told[u.ID] = true // nombrada dos veces, con el nombre de antes y el de ahora, se le avisa una
		if !s.reads(ctx, u.ID, sub.Project.ID) {
			continue // ni aviso ni suscripción para quien no lee el proyecto
		}
		id := u.ID
		sent, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
			RecipientUserID: &id, ProjectID: sub.Project.ID, Kind: "mention", SubjectKind: sub.Kind, SubjectKey: sub.Key,
			CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
		}})
		if err != nil {
			return err
		}
		if !sent {
			continue // ni se suscribe: lo que no avisa (bloqueo, tope, ya avisado) no deja siguiendo la conversación
		}
		if err := s.autoSubscribe(ctx, q, sub, id, ReasonMention); err != nil {
			return err
		}
	}
	if err := s.mentionTeams(ctx, q, sub, c, actor, body, toks, prev); err != nil {
		return err
	}
	var rest []string
	for _, h := range handles {
		if !isUser[h] {
			rest = append(rest, h)
		}
	}
	if len(rest) == 0 {
		return nil
	}
	agents, err := q.KnownAgentsOfSubject(ctx, store.KnownAgentsOfSubjectParams{ProjectID: sub.Project.ID, Names: rest, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return err
	}
	for _, a := range agents {
		a := a
		if a == actor.Name && actor.Kind == "agent" {
			continue
		}
		if _, err := s.notice(ctx, q, actor, outgoing{InsertNoticeParams: store.InsertNoticeParams{
			RecipientAgent: &a, ProjectID: sub.Project.ID, Kind: "mention", SubjectKind: sub.Kind, SubjectKey: sub.Key,
			CommentID: &c.ID, FromName: actor.Name, Excerpt: md.Excerpt(body, 160),
		}}); err != nil {
			return err
		}
	}
	return nil
}

// target dice a qué tipo de sujeto apunta una referencia y si existe. Issues y propuestas comparten la numeración: un `#7`
// (kind «issue») es uno u otro.
func (s *Service) target(ctx context.Context, q store.Querier, kind string, project uuid.UUID, key string) (Kind, bool, error) {
	names := []string{kind}
	if kind == "issue" {
		names = append(names, "proposal")
	}
	for _, name := range names {
		k, ok := s.KindOf(name)
		if !ok {
			continue
		}
		if k.Exists == nil {
			return k, true, nil
		}
		if ex, err := k.Exists(ctx, q, project, key); err != nil || ex {
			return k, ex, err
		}
	}
	return Kind{}, false, nil
}

// Citas a otro proyecto en una hora: a un mismo issue, cambio o propuesta, y en total. Pasado el tope el texto entra igual,
// sin cita.
const (
	maxForeignRefsSubjectHour = 20
	maxForeignRefsProjectHour = 100
)

type refTarget struct {
	project   uuid.UUID
	kind, key string
}

// mayCite dice si el texto puede dejar una cita nueva en el proyecto to. Un comentario la deja solo si quien lo escribe lee
// ese proyecto (para quien no, no existe) y no está bloqueado allí. El motivo de un cambio (commentID nil) no consta quién lo
// escribió al indexarlo: en otra organización solo cita proyectos públicos.
func (s *Service) mayCite(ctx context.Context, q *store.Queries, sub Subject, commentID, author *uuid.UUID, to store.Project, t refTarget) (bool, error) {
	if commentID != nil {
		if !CanRead(ctx, sub.Project.ID, t.project) {
			return false, nil
		}
		if author != nil {
			if blocked, err := blockedFrom(ctx, q, *author, to.ID, to.OrgID); err != nil || blocked {
				return false, err
			}
		}
	} else if to.OrgID != sub.Project.OrgID && to.Visibility != "public" {
		return false, nil
	}
	n, err := q.CountRecentForeignRefs(ctx, store.CountRecentForeignRefsParams{TargetProjectID: t.project, ProjectID: sub.Project.ID, TargetKind: t.kind, TargetKey: t.key})
	if err != nil {
		return false, err
	}
	return n.Subject < maxForeignRefsSubjectHour && n.Total < maxForeignRefsProjectHour, nil
}

// storeRefs guarda como referencias cruzadas los `@N`, `#N` y `proyecto@N` que apuntan a algo que existe. kept son las citas
// que ese texto ya tenía, y author, quien lo escribe. En seen, si no es nil, quedan anotados los destinos que nombra el texto.
func (s *Service) storeRefs(ctx context.Context, q *store.Queries, sub Subject, commentID, author *uuid.UUID, toks []md.Token, kept, seen map[refTarget]bool, news *[]foreignRef) error {
	orgSlug := sub.Project.OrgSlug
	for _, t := range toks {
		var kind string
		switch t.Kind {
		case md.TokLand:
			kind = "land"
		case md.TokItem:
			kind = "issue"
		default:
			continue
		}
		org := sub.Project.OrgID
		if t.Org != "" {
			if orgSlug == "" && sub.Project.OrgID != uuidNil {
				if o, err := q.OrgByID(ctx, sub.Project.OrgID); err == nil {
					orgSlug = o.Slug
				}
			}
			if t.Org != orgSlug {
				mine, err := antes.OrgSlugs(ctx, q, sub.Project.OrgID, orgSlug)
				if err != nil {
					return err
				}
				if !slices.Contains(mine, t.Org) {
					o, ok, err := orgNamed(ctx, q, t.Org)
					if err != nil {
						return err
					}
					if !ok || t.Project == "" || sub.Project.OrgID == uuidNil {
						continue
					}
					org = o.ID
				}
			}
		}
		save := func(ctx context.Context) error {
			target := sub.Project.ID
			if t.Project != "" {
				if org == uuidNil {
					return nil
				}
				p, err := antes.Project(ctx, q, org, t.Project)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				} else if err != nil {
					return err
				}
				target = p.ID
			}
			key := strconv.FormatUint(t.Num, 10)
			k, ok, err := s.target(ctx, q, kind, target, key)
			if err != nil {
				return err
			}
			if !ok || target == sub.Project.ID && k.Name == sub.Kind && key == sub.Key {
				return nil // no existe, o se referencia a sí mismo
			}
			to := refTarget{target, k.Name, key}
			if seen != nil {
				seen[to] = true
			}
			fresh := target != sub.Project.ID && !kept[to]
			var toOrg uuid.UUID
			if fresh {
				p, err := q.ProjectByID(ctx, target)
				if err != nil {
					return err
				}
				if ok, err := s.mayCite(ctx, q, sub, commentID, author, p, to); err != nil || !ok {
					return err
				}
				toOrg = p.OrgID
			}
			if err := q.InsertRef(ctx, store.InsertRefParams{
				ProjectID: sub.Project.ID, SourceKind: sub.Kind, SourceKey: sub.Key, CommentID: commentID,
				TargetProjectID: target, TargetKind: k.Name, TargetKey: key,
			}); err != nil {
				return err
			}
			if fresh {
				*news = append(*news, foreignRef{to, toOrg})
			}
			return nil
		}
		var err error
		if org == sub.Project.OrgID {
			err = save(ctx)
		} else {
			err = db.Seeing(ctx, org, "citar un proyecto de otra organización: saber si existe y si quien escribe lo lee", save)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var uuidNil = uuid.UUID{}

// NotifyProposalReviewRequest avisa a userID de que le pidieron revisar una propuesta. Es el mismo aviso que el de un land, sin
// solicitud en review_requests (esa tabla es por @N): quién puede recibirlo y los topes los aplica notice.
func (s *Service) NotifyProposalReviewRequest(ctx context.Context, sub Subject, userID uuid.UUID, from Actor, excerpt string) error {
	n := outgoing{InsertNoticeParams: store.InsertNoticeParams{RecipientUserID: &userID, ProjectID: sub.Project.ID,
		Kind: "review_request", SubjectKind: sub.Kind, SubjectKey: sub.Key, FromName: from.Name, Excerpt: md.Excerpt(excerpt, 160)}}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		_, err := s.notice(ctx, q, from, n)
		return err
	})
}
