package issues

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/antes"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Trasladar una discusión a otro proyecto de la misma organización. Sigue el camino de los issues (transfer.go): en el destino
// nace con su número, su título y su autor, y se lleva el texto y las respuestas (con autor y fecha), las reacciones, los
// votos, la encuesta, la respuesta aceptada, las etiquetas que el destino también tenga, quienes la siguen o la silenciaron,
// el bloqueo y el comentario fijado. El original queda en su sitio, cerrado, bloqueado, sin título y con lo copiado borrado
// (conv.RetireMoved), y su dirección lleva a la nueva (discussion_transfers). Lo oculto por moderación y lo borrado no viajan;
// si la raíz de un hilo no viaja, la primera respuesta que sí lo hace pasa a encabezarlo. La historia de ediciones se queda.

// Errores del traslado de una discusión.
var (
	ErrDiscussionNotFound = idioma.NuevoError(textos.IssuesDConvTrasNoExiste)
	ErrDiscussionSame     = idioma.NuevoError(textos.IssuesDConvTrasMismo)
	ErrDiscussionProject  = idioma.NuevoError(textos.IssuesDConvTrasProyecto)
	ErrDiscussionMoved    = idioma.NuevoError(textos.IssuesDConvTrasYa)
	ErrDiscussionHidden   = idioma.NuevoError(textos.IssuesDConvTrasOculta)
	ErrDiscussionReported = idioma.NuevoError(textos.IssuesDConvTrasReportada)
	ErrDiscussionCategory = idioma.NuevoError(textos.IssuesDConvTrasCategoria)
	ErrDiscussionWider    = idioma.NuevoError(textos.IssuesDConvTrasMasGente)
	ErrDiscussionChanged  = idioma.NuevoError(textos.IssuesDConvTrasCambio)
)

// movedDiscussionTitle es el título con el que queda el original: el suyo pasó al destino, que no todos pueden leer.
const movedDiscussionTitle = "Discusión trasladada a otro proyecto"

// DiscussionMoveInput es lo que se pide al trasladar.
type DiscussionMoveInput struct {
	Category     string // slug de la categoría del destino; vacío: la que se llame igual o sea del mismo tipo
	ConfirmWider bool   // acepta que el destino lo lea más gente que el origen
}

// DiscussionMoveResult dice dónde quedó y qué no pasó.
type DiscussionMoveResult struct {
	Number     int    // en el destino
	Category   string // slug
	Comments   int    // respuestas que pasaron
	LostLabels []string
	AnswerLost bool // la respuesta aceptada estaba oculta o borrada y no viajó
}

// audience ordena las visibilidades por cuánta gente lee.
func audience(visibility string) int {
	switch visibility {
	case "public":
		return 2
	case "internal":
		return 1
	}
	return 0
}

// pickDiscussionCategory es la categoría del destino: la pedida o, sin pedir, la del mismo nombre y tipo que la de origen, y
// si no la primera del mismo tipo. Una archivada no vale y, con respuesta aceptada, solo una de preguntas.
func pickDiscussionCategory(have, there []store.DiscussionCategory, current uuid.UUID, asked string, answered bool) (store.DiscussionCategory, bool) {
	fits := func(c store.DiscussionCategory) bool { return !c.Archived && (!answered || c.Kind == "pregunta") }
	if asked != "" {
		for _, c := range there {
			if c.Slug == asked && fits(c) {
				return c, true
			}
		}
		return store.DiscussionCategory{}, false
	}
	var from store.DiscussionCategory
	for _, c := range have {
		if c.ID == current {
			from = c
		}
	}
	for _, c := range there {
		if c.Slug == from.Slug && c.Kind == from.Kind && fits(c) {
			return c, true
		}
	}
	for _, c := range there {
		if c.Kind == from.Kind && fits(c) {
			return c, true
		}
	}
	if from.Kind == "encuesta" { // sin otra de ese formato, la de origen «Encuestas»
		for _, c := range there {
			if c.Slug == "encuestas" && fits(c) {
				return c, true
			}
		}
	}
	return store.DiscussionCategory{}, false
}

// projectLink es un enlace de markdown a una página de un proyecto, con los paréntesis que lo envuelvan.
var projectLink = regexp.MustCompile(`( \()?!?\[((?:\\.|[^\[\]\\])*)\]\(/[^/()\s]+/([^/()?#\s]+)(?:[/?#][^()\s]*)?\)(\))?`)

// carryText lleva un texto al destino. Sus `#12` y `@7` pasan a nombrar el origen; si el destino lo lee más gente, no se
// nombra: quedan como texto, sin enlace, y de los enlaces a sus páginas queda solo el texto (el que va entre paréntesis, como
// el de una cita, se va entero).
func (s *Service) carryText(ctx context.Context, body string, from conv.Project, wider bool) (string, error) {
	if !wider {
		return carry(ctx, body, from.Slug)
	}
	var failed error
	body = projectLink.ReplaceAllStringFunc(body, func(m string) string {
		x := projectLink.FindStringSubmatch(m)
		// Por el proyecto y no por el texto: el enlace puede llevar un nombre que tuvo antes.
		p, err := antes.Project(ctx, s.q, from.OrgID, x[3])
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			failed = err
		}
		if err != nil || p.ID != from.ID {
			return m
		}
		if x[1] != "" && x[4] != "" {
			return ""
		}
		return x[1] + x[2] + x[4]
	})
	if failed != nil {
		return "", failed
	}
	const mark = "jighuborigen0"
	out, err := md.Qualify(ctx, body, mark)
	if err != nil {
		return "", err
	}
	out = strings.NewReplacer(mark+"#", "(proyecto de origen) n.º ", mark+"@", "(proyecto de origen) cambio ").Replace(out)
	return trimImported(out), nil
}

// TransferDiscussion traslada la discusión `number` de `from` a `to`. Quien llama comprueba que el actor mantiene los dos
// (project.settings) y que el destino ya tiene sembradas sus categorías.
func (s *Service) TransferDiscussion(ctx context.Context, from conv.Project, number int, to conv.Project, actor conv.Actor, in DiscussionMoveInput) (DiscussionMoveResult, error) {
	var res DiscussionMoveResult
	if from.ID == to.ID {
		return res, ErrDiscussionSame
	}
	src, err := s.q.ProjectByID(ctx, from.ID)
	if err != nil {
		return res, err
	}
	dst, err := s.q.ProjectByID(ctx, to.ID)
	if err != nil || dst.OrgID != from.OrgID || dst.ArchivedAt.Valid || !dst.DiscussionsOn || dst.DiscussionsReadOnly {
		return res, ErrDiscussionProject
	}
	to = conv.Project{ID: dst.ID, OrgID: dst.OrgID, OrgSlug: from.OrgSlug, Slug: dst.Slug}
	if _, err := s.q.GetDiscussionTransferFrom(ctx, store.GetDiscussionTransferFromParams{FromProjectID: from.ID, FromNumber: int32(number)}); err == nil {
		return res, ErrDiscussionMoved
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return res, err
	}
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: from.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return res, ErrDiscussionNotFound
	} else if err != nil {
		return res, err
	}
	if d.Hidden {
		return res, ErrDiscussionHidden
	}
	key := strconv.Itoa(number)
	reported, err := s.q.DiscussionHasOpenReport(ctx, store.DiscussionHasOpenReportParams{TargetID: from.ID.String() + ":" + key, ProjectID: from.ID, SubjectKey: key})
	if err != nil {
		return res, err
	}
	if reported {
		return res, ErrDiscussionReported
	}
	have, err := s.q.ListDiscussionCategories(ctx, from.ID)
	if err != nil {
		return res, err
	}
	there, err := s.q.ListDiscussionCategories(ctx, to.ID)
	if err != nil {
		return res, err
	}
	cat, ok := pickDiscussionCategory(have, there, d.CategoryID, in.Category, d.AnswerCommentID != nil)
	if !ok {
		return res, ErrDiscussionCategory
	}
	res.Category = cat.Slug
	wider := audience(dst.Visibility) > audience(src.Visibility)
	if wider && !in.ConfirmWider {
		return res, ErrDiscussionWider
	}
	srcSub := conv.Subject{Project: from, Kind: "discussion", Key: key}
	rows, err := s.q.ListComments(ctx, store.ListCommentsParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
	if err != nil {
		return res, err
	}
	// Los textos se traducen antes de escribir nada: si no se puede, la discusión se queda donde está.
	carried := map[uuid.UUID]string{}
	for _, c := range rows {
		if c.DeletedAt.Valid {
			continue
		}
		if carried[c.ID], err = s.carryText(ctx, c.Body, from, wider); err != nil {
			return res, err
		}
	}
	// Quien no puede leer el destino no se lleva su suscripción; un silencio se conserva siempre.
	all, err := s.q.ListDiscussionSubscriptions(ctx, store.ListDiscussionSubscriptionsParams{ProjectID: from.ID, SubjectKey: key})
	if err != nil {
		return res, err
	}
	var subs []store.ListDiscussionSubscriptionsRow
	for _, x := range all {
		if x.State == conv.SubMuted || s.userReads(ctx, x.UserID, from.ID, to.ID) {
			subs = append(subs, x)
		}
	}
	applied, err := s.labels.ForSubjects(ctx, from, "discussion", []string{key})
	if err != nil {
		return res, err
	}
	effective, err := s.labels.Effective(ctx, to)
	if err != nil {
		return res, err
	}
	byName := map[string]uuid.UUID{}
	for _, l := range effective {
		byName[strings.ToLower(l.Name)] = l.ID
	}
	var labelIDs []uuid.UUID
	for _, l := range applied[key] {
		if id, ok := byName[strings.ToLower(l.Name)]; ok {
			labelIDs = append(labelIDs, id)
		} else {
			res.LostLabels = append(res.LostLabels, l.Name)
		}
	}

	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		now, err := q.LockDiscussion(ctx, store.LockDiscussionParams{ProjectID: from.ID, Number: int32(number)})
		if err != nil {
			return err
		}
		// Con la fila bloqueada se vuelve a mirar lo que decide: otro traslado, ocultarla, una respuesta marcada entretanto.
		if _, err := q.GetDiscussionTransferFrom(ctx, store.GetDiscussionTransferFromParams{FromProjectID: from.ID, FromNumber: int32(number)}); err == nil {
			return ErrDiscussionMoved
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if now.Hidden {
			return ErrDiscussionHidden
		}
		if now.AnswerCommentID != nil && cat.Kind != "pregunta" || cat.Kind == "encuesta" && !now.Poll {
			return ErrDiscussionCategory
		}
		srcNow, err := q.ProjectByID(ctx, from.ID)
		if err != nil {
			return err
		}
		dstNow, err := q.ProjectByID(ctx, to.ID)
		if err != nil {
			return err
		}
		if (audience(dstNow.Visibility) > audience(srcNow.Visibility)) != wider {
			return ErrDiscussionChanged
		}
		if err := q.LockDiscussionNumbers(ctx, to.ID.String()); err != nil {
			return err
		}
		n, err := q.NextDiscussionNumber(ctx, to.ID)
		if err != nil {
			return err
		}
		// Cada traslado crea otra discusión y deja la anterior: cuenta como una escritura, solo si llega a hacerse.
		if err := s.conv.ChargeIn(ctx, q, actor, to.ID, conv.WriteComment, 0); err != nil {
			return err
		}
		moved, err := q.InsertDiscussionTransferred(ctx, store.InsertDiscussionTransferredParams{ToProject: to.ID, Number: n, CategoryID: cat.ID, FromID: now.ID})
		if err != nil {
			return err
		}
		res.Number = int(n)
		dstSub := conv.Subject{Project: to, Kind: "discussion", Key: strconv.Itoa(int(n))}
		desc, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key})
		if err != nil {
			return err
		}

		// Lo escrito entretanto detiene el traslado; lo borrado no viaja. La moderación se lee con los originales bloqueados.
		current, err := q.ListComments(ctx, store.ListCommentsParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
		if err != nil {
			return err
		}
		for _, c := range current {
			if _, ok := carried[c.ID]; !ok && !c.DeletedAt.Valid {
				return ErrDiscussionChanged
			}
		}
		originals := map[uuid.UUID]store.ConvComment{}
		for _, c := range rows {
			if _, ok := carried[c.ID]; !ok {
				continue
			}
			old, err := q.LockComment(ctx, c.ID)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			if old.DeletedAt.Valid {
				continue
			}
			if old.Rev != c.Rev {
				return ErrDiscussionChanged
			}
			originals[c.ID] = old
		}
		mods, err := q.ListConvModeration(ctx, store.ListConvModerationParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
		if err != nil {
			return err
		}
		hidden := hiddenOf(mods)

		newID := map[uuid.UUID]uuid.UUID{}
		// move lleva lo que cuelga de un comentario a su copia y retira el original.
		move := func(old store.ConvComment, id uuid.UUID) error {
			newID[old.ID] = id
			if err := q.CopyReactions(ctx, store.CopyReactionsParams{FromComment: old.ID, ToComment: id}); err != nil {
				return err
			}
			if err := q.MoveDiscussionVotes(ctx, store.MoveDiscussionVotesParams{ToDiscussion: moved.ID, ToTarget: id, FromDiscussion: now.ID, FromTarget: old.ID}); err != nil {
				return err
			}
			if err := q.MoveIssueImages(ctx, store.MoveIssueImagesParams{FromComment: old.ID, ToProject: to.ID, ToComment: id}); err != nil {
				return err
			}
			if err := q.MoveDiscussionPin(ctx, store.MoveDiscussionPinParams{ToProject: to.ID, ToKey: dstSub.Key, ToComment: id, FromProject: from.ID, FromComment: old.ID}); err != nil {
				return err
			}
			return s.conv.RetireMoved(ctx, q, old, actor, to.ID, id, len(carried[old.ID]))
		}
		for _, c := range rows {
			old, ok := originals[c.ID]
			if !ok || c.Role != "description" {
				continue
			}
			if old.Body != "" {
				if err := q.SetTransferredDescription(ctx, store.SetTransferredDescriptionParams{
					ID: desc.ID, Body: carried[c.ID], AuthorKind: c.AuthorKind, AuthorID: c.AuthorID, AuthorName: c.AuthorName, CreatedAt: c.CreatedAt,
				}); err != nil {
					return err
				}
			}
			// Una descripción oculta llega oculta.
			if m, ok := hidden[c.ID]; ok {
				if _, err := q.InsertConvHidden(ctx, store.InsertConvHiddenParams{ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key, CommentID: &desc.ID, Reason: m.Reason, ByID: m.ByID, ByName: m.ByName}); err != nil {
					return err
				}
			}
			if err := move(old, desc.ID); err != nil {
				return err
			}
		}
		movable := func(c store.ConvComment) bool {
			_, ok := originals[c.ID]
			return ok && c.Role == "comment" && !isHidden(hidden, c.ID) && strings.TrimSpace(c.Body) != ""
		}
		heads := map[uuid.UUID]uuid.UUID{} // raíz de origen → la que encabeza el hilo en el destino
		copyOne := func(c store.ConvComment, thread *uuid.UUID) (uuid.UUID, error) {
			id, err := q.InsertTransferredDiscussionComment(ctx, store.InsertTransferredDiscussionCommentParams{
				ProjectID: to.ID, SubjectKey: dstSub.Key, ThreadID: thread, AuthorKind: c.AuthorKind, AuthorID: c.AuthorID, AuthorName: c.AuthorName,
				Body: carried[c.ID], CreatedAt: c.CreatedAt, EditedAt: c.EditedAt, ResolvedAt: c.ResolvedAt, ResolvedBy: c.ResolvedBy,
			})
			if err != nil {
				return id, err
			}
			res.Comments++
			return id, move(originals[c.ID], id)
		}
		for _, c := range rows { // primero las raíces de hilo…
			if c.ThreadID == nil && movable(c) {
				id, err := copyOne(c, nil)
				if err != nil {
					return err
				}
				heads[c.ID] = id
			}
		}
		for _, c := range rows { // …y después las respuestas
			if c.ThreadID == nil || !movable(c) {
				continue
			}
			var thread *uuid.UUID
			if head, ok := heads[*c.ThreadID]; ok {
				thread = &head
			}
			id, err := copyOne(c, thread)
			if err != nil {
				return err
			}
			if thread == nil {
				heads[*c.ThreadID] = id
			}
		}

		if now.AnswerCommentID != nil {
			if answer, ok := newID[*now.AnswerCommentID]; ok {
				if err := q.SetTransferredDiscussionAnswer(ctx, store.SetTransferredDiscussionAnswerParams{Answer: answer, ID: moved.ID}); err != nil {
					return err
				}
			} else {
				res.AnswerLost = true
			}
		}
		if err := q.MoveDiscussionVotes(ctx, store.MoveDiscussionVotesParams{ToDiscussion: moved.ID, ToTarget: moved.ID, FromDiscussion: now.ID, FromTarget: now.ID}); err != nil {
			return err
		}
		if err := q.MoveDiscussionPollOptions(ctx, store.MoveDiscussionPollOptionsParams{ToDiscussion: moved.ID, FromDiscussion: now.ID}); err != nil {
			return err
		}
		if err := q.MoveDiscussionPollVotes(ctx, store.MoveDiscussionPollVotesParams{ToDiscussion: moved.ID, FromDiscussion: now.ID}); err != nil {
			return err
		}
		if err := q.MoveDiscussionPollPicks(ctx, store.MoveDiscussionPollPicksParams{ToDiscussion: moved.ID, FromDiscussion: now.ID}); err != nil {
			return err
		}
		for _, id := range labelIDs {
			if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: id, ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key, AppliedBy: actor.Name}); err != nil {
				return err
			}
		}
		for _, x := range subs {
			if err := q.CopyDiscussionSubscription(ctx, store.CopyDiscussionSubscriptionParams{ProjectID: to.ID, SubjectKey: dstSub.Key, UserID: x.UserID, State: x.State, Reason: x.Reason}); err != nil {
				return err
			}
		}
		if err := q.DeleteDiscussionSubscriptions(ctx, store.DeleteDiscussionSubscriptionsParams{ProjectID: from.ID, SubjectKey: key}); err != nil {
			return err
		}
		for _, m := range mods {
			if m.Kind != "locked" {
				continue
			}
			if _, err := q.InsertConvLock(ctx, store.InsertConvLockParams{ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key, Reason: m.Reason, ByID: m.ByID, ByName: m.ByName}); err != nil {
				return err
			}
		}
		if err := q.ClearDiscussionNoticeExcerpts(ctx, store.ClearDiscussionNoticeExcerptsParams{ProjectID: from.ID, SubjectKey: key}); err != nil {
			return err
		}
		if err := q.RetireTransferredDiscussion(ctx, store.RetireTransferredDiscussionParams{Title: movedDiscussionTitle, Closer: actor.UserID, ID: now.ID}); err != nil {
			return err
		}
		err = q.InsertDiscussionTransfer(ctx, store.InsertDiscussionTransferParams{FromProjectID: from.ID, FromNumber: int32(number), ToProjectID: to.ID, ToNumber: n, TransferredBy: actor.Name})
		if isUnique(err) {
			return ErrDiscussionMoved
		}
		return err
	})
	return res, err
}

// DiscussionMovedTo dice si la discusión se trasladó y dónde está ahora, siguiendo la cadena. Quien llama mira si puede leer
// el destino antes de decirlo.
func (s *Service) DiscussionMovedTo(ctx context.Context, projectID uuid.UUID, number int) (Moved, bool, error) {
	var out Moved
	found := false
	for hop := 0; hop < maxTransferHops; hop++ {
		r, err := s.q.GetDiscussionTransferFrom(ctx, store.GetDiscussionTransferFromParams{FromProjectID: projectID, FromNumber: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return out, found, nil
		} else if err != nil {
			return Moved{}, false, err
		}
		out = Moved{ToProjectID: r.ToProjectID, ToProject: r.ToProjectSlug, ToNumber: int(r.ToNumber), By: r.TransferredBy, At: r.TransferredAt.Time}
		found = true
		projectID, number = r.ToProjectID, int(r.ToNumber)
	}
	return out, found, nil
}

// DiscussionTransferInfo es de dónde vino y a dónde fue una discusión (un solo salto). El otro proyecto solo se nombra a
// quien puede leerlo.
func (s *Service) DiscussionTransferInfo(ctx context.Context, p conv.Project, number int) (TransferInfo, error) {
	return s.DiscussionTransferInfoFrom(ctx, p, number, false)
}

// DiscussionTransferInfoFrom es DiscussionTransferInfo para quien ya sabe (DiscussionMovedTo) que la discusión sigue aquí.
func (s *Service) DiscussionTransferInfoFrom(ctx context.Context, p conv.Project, number int, stayed bool) (TransferInfo, error) {
	var out TransferInfo
	note := func(ctx context.Context, other uuid.UUID, slug string, n int, by string, at pgtype.Timestamptz) *TransferNote {
		t := &TransferNote{Number: n, By: by, At: at.Time}
		if conv.CanRead(ctx, p.ID, other) {
			t.Project = slug
		} else {
			t.Hidden, t.Number = true, 0
		}
		return t
	}
	err := db.Juntas(ctx,
		func(ctx context.Context) error {
			if stayed {
				return nil
			}
			if r, err := s.q.GetDiscussionTransferFrom(ctx, store.GetDiscussionTransferFromParams{FromProjectID: p.ID, FromNumber: int32(number)}); err == nil {
				out.To = note(ctx, r.ToProjectID, r.ToProjectSlug, int(r.ToNumber), r.TransferredBy, r.TransferredAt)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			return nil
		},
		func(ctx context.Context) error {
			if r, err := s.q.GetDiscussionTransferTo(ctx, store.GetDiscussionTransferToParams{ToProjectID: p.ID, ToNumber: int32(number)}); err == nil {
				out.From = note(ctx, r.FromProjectID, r.FromProjectSlug, int(r.FromNumber), r.TransferredBy, r.TransferredAt)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			return nil
		},
	)
	return out, err
}
