package issues

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Transferir un issue a otro proyecto de la misma organización. El issue nace en el destino con su título, su descripción, sus
// comentarios (con el autor y la fecha de origen), las reacciones, las suscripciones y silencios, el bloqueo de la conversación,
// las etiquetas que el destino también tenga (por nombre), el hito del mismo título, los mismos asignados; en el origen se
// cierra como «no se hará» y su URL redirige para siempre al nuevo (tabla `issue_transfers`). Lo que se lleva deja de leerse en el
// origen en la misma transacción: el texto copiado queda borrado (conv.RetireMoved) y el título, sustituido. Las relaciones solo valen dentro de un
// proyecto: transfer_relations.go. Guía: docs/ISSUES.md, «Transferir un issue».

// Errores de la transferencia.
var (
	ErrTransferSame    = idioma.NuevoError(textos.IssuesETransferMismo)
	ErrTransferProject = idioma.NuevoError(textos.IssuesETransferProyecto)
	ErrTransferred     = idioma.NuevoError(textos.IssuesETransferido)
	ErrTransferChanged = idioma.NuevoError(textos.IssuesETransferCambio)
)

// transferredTitle es el título con el que queda el original: el suyo pasó al destino, que no todos pueden leer.
const transferredTitle = "Issue transferido a otro proyecto"

// ShownTitle es title como se pinta: el que queda en un original transferido, en el idioma de quien mira. Solo para pintar:
// lo guardado se compara tal cual.
func ShownTitle(ctx context.Context, title string) string {
	if title == transferredTitle {
		return textos.IssuesNTituloTransferido.T(ctx)
	}
	return title
}

// maxTransferHops es el tope de saltos al seguir una cadena de transferencias (A a B, B a C…).
const maxTransferHops = 8

// Moved es dónde está hoy un issue que se transfirió.
type Moved struct {
	ToProjectID uuid.UUID
	ToProject   string // slug
	ToNumber    int
	By          string
	At          time.Time
}

// MovedTo dice si el issue se transfirió y dónde está ahora, siguiendo la cadena si el destino también se transfirió.
func (s *Service) MovedTo(ctx context.Context, projectID uuid.UUID, number int) (Moved, bool, error) {
	var out Moved
	found := false
	for hop := 0; hop < maxTransferHops; hop++ {
		r, err := s.q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: projectID, FromNumber: int32(number)})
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

// TransferNote es lo que la ficha de un issue dice de su transferencia.
type TransferNote struct {
	Project string // slug del otro proyecto; vacío si Hidden
	Number  int
	By      string
	At      time.Time
	Hidden  bool // el otro proyecto es uno que quien mira no puede leer: se dice que hubo, no de dónde ni a dónde
}

// TransferInfo es el rastro de una transferencia visto desde un issue: de dónde vino (From) y a dónde fue (To).
type TransferInfo struct {
	From, To *TransferNote
}

// TransferInfoOf devuelve de dónde vino y a dónde fue el issue (nil si no se transfirió en ese sentido). Un solo salto: el destino
// directo, no el final de la cadena.
func (s *Service) TransferInfoOf(ctx context.Context, p conv.Project, number int) (TransferInfo, error) {
	return s.TransferInfoFrom(ctx, p, number, false)
}

// TransferInfoFrom es TransferInfoOf para quien ya sabe (MovedTo) que el issue sigue aquí: stayed ahorra volver a preguntar a
// dónde se fue.
func (s *Service) TransferInfoFrom(ctx context.Context, p conv.Project, number int, stayed bool) (TransferInfo, error) {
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
			if r, err := s.q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: p.ID, FromNumber: int32(number)}); err == nil {
				out.To = note(ctx, r.ToProjectID, r.ToProjectSlug, int(r.ToNumber), r.TransferredBy, r.TransferredAt)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			return nil
		},
		func(ctx context.Context) error {
			if r, err := s.q.GetIssueTransferTo(ctx, store.GetIssueTransferToParams{ToProjectID: p.ID, ToNumber: int32(number)}); err == nil {
				out.From = note(ctx, r.FromProjectID, r.FromProjectSlug, int(r.FromNumber), r.TransferredBy, r.TransferredAt)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			return nil
		},
	)
	return out, err
}

// TransferResult dice qué se llevó el issue transferido.
type TransferResult struct {
	Issue         Issue    // el nuevo, en el destino
	LostLabels    []string // etiquetas del origen que el destino no tiene
	LostMilestone string   // hito del origen que el destino no tiene (por título)
	Comments      int      // comentarios que pasaron
	Released      []Link   // relaciones del original que se soltaron, con los números del origen
}

// Transfer lleva el issue `number` de `from` al proyecto `to`, que debe ser de la misma organización y no estar archivado. Quien
// llama comprueba que el actor tiene `project.land` en los dos. Dentro de una transacción nace el nuevo issue con todo lo suyo y
// queda anotada la transferencia; después se cierra el origen como «no se hará» (si seguía abierto) y los dos issues lo anotan en su línea
// de tiempo. Un issue ya transferido no se vuelve a transferir; sí puede serlo el nuevo.
func (s *Service) Transfer(ctx context.Context, from conv.Project, number int, to conv.Project, actor conv.Actor) (TransferResult, error) {
	return s.transfer(ctx, from, number, to, actor, false)
}

// transfer es Transfer; con plan hace las mismas comprobaciones y vuelve antes de escribir nada, con los comentarios que
// viajarían y lo que se perdería (sin Issue: el número nuevo solo se sabe al moverlo).
func (s *Service) transfer(ctx context.Context, from conv.Project, number int, to conv.Project, actor conv.Actor, plan bool) (TransferResult, error) {
	var res TransferResult
	if from.ID == to.ID {
		return res, ErrTransferSame
	}
	dst, err := s.q.ProjectByID(ctx, to.ID)
	if err != nil || dst.OrgID != from.OrgID || dst.ArchivedAt.Valid {
		return res, ErrTransferProject
	}
	if dst.IssuesOff {
		return res, &textos.IssuesEDetalle{Causa: ErrTransferProject, Frase: func(ctx context.Context) string {
			return textos.IssuesETransferApagados.T(ctx, textos.IssuesETransferProyecto.T(ctx))
		}}
	}
	to = conv.Project{ID: dst.ID, OrgID: dst.OrgID, OrgSlug: from.OrgSlug, Slug: dst.Slug}
	own, err := s.q.ProjectByID(ctx, from.ID)
	if err != nil {
		return res, err
	}
	// Como en las discusiones: si el destino lo lee más gente, los textos que viajan no nombran el origen.
	wider := audience(dst.Visibility) > audience(own.Visibility)
	src, err := s.Load(ctx, from, number)
	if err != nil {
		return res, err
	}
	if _, err := s.q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: from.ID, FromNumber: int32(number)}); err == nil {
		return res, ErrTransferred
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return res, err
	}
	srcSub := Subject(from, number)
	rows, err := s.q.ListComments(ctx, store.ListCommentsParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
	if err != nil {
		return res, err
	}
	mods, err := s.q.ListConvModeration(ctx, store.ListConvModerationParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
	if err != nil {
		return res, err
	}
	hidden := hiddenOf(mods)
	var lock *store.ConvModeration
	for i, m := range mods {
		if m.Kind == "locked" {
			lock = &mods[i]
		}
	}
	// Quien ya no puede leer el destino no se lleva su suscripción; un silencio se conserva siempre.
	all, err := s.q.ListIssueSubscriptions(ctx, store.ListIssueSubscriptionsParams{ProjectID: from.ID, SubjectKey: srcSub.Key})
	if err != nil {
		return res, err
	}
	var subs []store.ListIssueSubscriptionsRow
	for _, x := range all {
		if x.State == conv.SubMuted || s.userReads(ctx, x.UserID, from.ID, to.ID) {
			subs = append(subs, x)
		}
	}
	have, err := s.labels.Effective(ctx, to)
	if err != nil {
		return res, err
	}
	byName := map[string]uuid.UUID{}
	for _, l := range have {
		byName[strings.ToLower(l.Name)] = l.ID
	}
	var labelIDs []uuid.UUID
	for _, l := range src.Labels {
		if id, ok := byName[strings.ToLower(l.Name)]; ok {
			labelIDs = append(labelIDs, id)
		} else {
			res.LostLabels = append(res.LostLabels, l.Name)
		}
	}
	assignees, err := s.q.ListAssignees(ctx, src.ID)
	if err != nil {
		return res, err
	}

	// Los textos se traducen antes de escribir nada: si no se puede, el issue se queda donde está.
	carried := map[uuid.UUID]string{}
	for _, c := range rows {
		if c.DeletedAt.Valid || (c.Role != "description" && isHidden(hidden, c.ID)) {
			continue
		}
		if carried[c.ID], err = s.carryText(ctx, c.Body, from, wider); err != nil {
			return res, err
		}
	}

	if plan {
		if src.MilestoneTitle != "" {
			if _, err := s.q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: to.ID, Lower: src.MilestoneTitle}); errors.Is(err, pgx.ErrNoRows) {
				res.LostMilestone = src.MilestoneTitle
			} else if err != nil {
				return res, err
			}
		}
		// Como al moverlos: las raíces de hilo y, de las respuestas, las de una raíz que pasa.
		roots := map[uuid.UUID]bool{}
		for _, replies := range []bool{false, true} {
			for _, c := range rows {
				_, ok := carried[c.ID]
				if !ok || c.Role != "comment" || isHidden(hidden, c.ID) || strings.TrimSpace(c.Body) == "" || (c.ThreadID != nil) != replies {
					continue
				}
				if !replies {
					roots[c.ID] = true
				} else if !roots[*c.ThreadID] {
					continue
				}
				res.Comments++
			}
		}
		return res, nil
	}

	if err := s.keepBorrowed(ctx, from, carried); err != nil {
		return res, err
	}

	var newRow store.Issue
	var closed *store.Issue
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		ownNow, err := q.ProjectByID(ctx, from.ID)
		if err != nil {
			return err
		}
		dstNow, err := q.ProjectByID(ctx, to.ID)
		if err != nil {
			return err
		}
		if (audience(dstNow.Visibility) > audience(ownNow.Visibility)) != wider {
			return ErrTransferChanged
		}
		var milestoneID *uuid.UUID
		if src.MilestoneTitle != "" {
			if m, err := q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: to.ID, Lower: src.MilestoneTitle}); err == nil {
				milestoneID = &m.ID
			} else if errors.Is(err, pgx.ErrNoRows) {
				res.LostMilestone = src.MilestoneTitle
			} else {
				return err
			}
		}
		n, err := NextNumber(ctx, q, to.ID)
		if err != nil {
			return err
		}
		// Cada traslado crea otro issue y deja el anterior: cuenta como una escritura, solo si llega a hacerse.
		if err := s.conv.ChargeIn(ctx, q, actor, to.ID, conv.WriteComment, 0); err != nil {
			return err
		}
		now := s.Now()
		params := store.InsertIssueTransferredParams{
			ProjectID: to.ID, Number: int32(n), Title: src.Title, Kind: src.Kind, State: "open", Status: src.Status, Accepted: src.Accepted,
			AuthorKind: src.Author.Kind, AuthorID: src.AuthorID, AuthorName: src.Author.Name, MilestoneID: milestoneID,
			CreatedAt: tstz(src.CreatedAt), UpdatedAt: tstz(now), Locked: src.Locked, LockReason: src.LockReason,
		}
		if !src.Open() {
			// Un issue ya cerrado llega cerrado, con su motivo (un duplicado lo era de un número del origen: allí no significa nada).
			reason := src.CloseReason
			if reason == Duplicate {
				reason = NotPlanned
			}
			by := src.ClosedBy
			params.State, params.CloseReason, params.ClosedBy, params.Status = "closed", &reason, &by, "todo"
			if src.ClosedAt != nil {
				params.ClosedAt = tstz(*src.ClosedAt)
			} else {
				params.ClosedAt = tstz(now)
			}
			// Si lo cerró un land, el nuevo lo recuerda: revertir ese land lo reabre aquí.
			if src.ClosedByTx > 0 {
				tx, land := int64(src.ClosedByTx), src.ClosedByProjectID
				if land == uuid.Nil {
					land = from.ID
				}
				params.ClosedByTx = &tx
				if land != to.ID {
					params.ClosedByProjectID = &land
				}
			}
		}
		if newRow, err = q.InsertIssueTransferred(ctx, params); err != nil {
			return err
		}
		if err := q.CopyIssueImportedAt(ctx, store.CopyIssueImportedAtParams{ToID: newRow.ID, FromID: src.ID}); err != nil {
			return err
		}
		if err := q.CopyIssueEstimate(ctx, store.CopyIssueEstimateParams{FromID: src.ID, ToID: newRow.ID}); err != nil {
			return err
		}
		if err := q.ClearIssueEstimate(ctx, src.ID); err != nil {
			return err
		}
		if err := q.CopyIssueDue(ctx, store.CopyIssueDueParams{FromID: src.ID, ToID: newRow.ID}); err != nil {
			return err
		}
		if src.TypeID != nil { // el destino es de la misma organización: el tipo vale allí
			if _, err := q.SetIssueType(ctx, store.SetIssueTypeParams{ProjectID: to.ID, Number: int32(n), TypeID: src.TypeID}); err != nil {
				return err
			}
			newRow.TypeID = src.TypeID
		}
		if err := ensureScanState(ctx, q, to.ID); err != nil {
			return err
		}
		dstSub := Subject(to, n)
		desc, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key})
		if err != nil {
			return err
		}
		was, err := q.RetireIssueTitle(ctx, store.RetireIssueTitleParams{ProjectID: from.ID, Number: int32(number), Title: transferredTitle})
		if err != nil {
			return err
		}
		if was != src.Title {
			return ErrTransferChanged
		}
		if err := q.ClearIssueNoticeExcerpts(ctx, store.ClearIssueNoticeExcerptsParams{ProjectID: from.ID, SubjectKey: srcSub.Key}); err != nil {
			return err
		}
		// Los originales se bloquean y se vuelven a leer: lo borrado entretanto no viaja y lo editado detiene el traslado. La
		// moderación se lee después, porque ocultar uno bloqueado espera a que esto termine.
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
				return ErrTransferChanged
			}
			originals[c.ID] = old
		}
		mods, err := q.ListConvModeration(ctx, store.ListConvModerationParams{ProjectID: from.ID, SubjectKind: srcSub.Kind, SubjectKey: srcSub.Key})
		if err != nil {
			return err
		}
		hidden := hiddenOf(mods)
		newID := map[uuid.UUID]uuid.UUID{}
		for _, c := range rows {
			old, ok := originals[c.ID]
			if !ok || c.Role != "description" {
				continue
			}
			if err := q.CopyReactions(ctx, store.CopyReactionsParams{FromComment: c.ID, ToComment: desc.ID}); err != nil {
				return err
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
			if err := q.MoveIssueImages(ctx, store.MoveIssueImagesParams{FromComment: c.ID, ToProject: to.ID, ToComment: desc.ID}); err != nil {
				return err
			}
			if err := s.conv.RetireMoved(ctx, q, old, actor, to.ID, desc.ID, len(carried[c.ID])); err != nil {
				return err
			}
		}
		copyOne := func(c store.ConvComment, thread *uuid.UUID) error {
			id, err := q.InsertTransferredComment(ctx, store.InsertTransferredCommentParams{
				ProjectID: to.ID, SubjectKey: dstSub.Key, ThreadID: thread, AuthorKind: c.AuthorKind, AuthorID: c.AuthorID, AuthorName: c.AuthorName,
				Body: carried[c.ID], CreatedAt: c.CreatedAt, EditedAt: c.EditedAt,
			})
			if err != nil {
				return err
			}
			newID[c.ID] = id
			res.Comments++
			if err := q.CopyReactions(ctx, store.CopyReactionsParams{FromComment: c.ID, ToComment: id}); err != nil {
				return err
			}
			if err := q.MoveIssueImages(ctx, store.MoveIssueImagesParams{FromComment: c.ID, ToProject: to.ID, ToComment: id}); err != nil {
				return err
			}
			return s.conv.RetireMoved(ctx, q, originals[c.ID], actor, to.ID, id, len(carried[c.ID]))
		}
		movable := func(c store.ConvComment) bool {
			_, ok := originals[c.ID]
			return ok && c.Role == "comment" && !isHidden(hidden, c.ID) && strings.TrimSpace(c.Body) != ""
		}
		for _, c := range rows { // primero las raíces de hilo…
			if c.ThreadID == nil && movable(c) {
				if err := copyOne(c, nil); err != nil {
					return err
				}
			}
		}
		for _, c := range rows { // …y después sus respuestas, solo si la raíz pasó
			if c.ThreadID == nil || !movable(c) {
				continue
			}
			if root, ok := newID[*c.ThreadID]; ok {
				if err := copyOne(c, &root); err != nil {
					return err
				}
			}
		}
		for _, id := range labelIDs {
			if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: id, ProjectID: to.ID, SubjectKind: "issue", SubjectKey: dstSub.Key, AppliedBy: actor.Name}); err != nil {
				return err
			}
		}
		for _, a := range assignees {
			if _, err := q.AssignIssue(ctx, store.AssignIssueParams{IssueID: newRow.ID, Name: a.Name, Kind: a.Kind, UserID: a.UserID, AssignedBy: actor.Name}); err != nil {
				return err
			}
		}
		for _, x := range subs {
			if err := q.CopyIssueSubscription(ctx, store.CopyIssueSubscriptionParams{ProjectID: to.ID, SubjectKey: dstSub.Key, UserID: x.UserID, State: x.State, Reason: x.Reason}); err != nil {
				return err
			}
		}
		if lock != nil {
			if _, err := q.InsertConvLock(ctx, store.InsertConvLockParams{ProjectID: to.ID, SubjectKind: dstSub.Kind, SubjectKey: dstSub.Key, Reason: lock.Reason, ByID: lock.ByID, ByName: lock.ByName}); err != nil {
				return err
			}
		}
		err = q.InsertIssueTransfer(ctx, store.InsertIssueTransferParams{FromProjectID: from.ID, FromNumber: int32(number), ToProjectID: to.ID, ToNumber: int32(n), TransferredBy: actor.Name})
		if isUnique(err) {
			return ErrTransferred // otra petición lo transfirió a la vez
		}
		if err != nil {
			return err
		}
		// El original se cierra con el traslado: después ya no hay cómo repetirlo y su dirección lleva al nuevo.
		reason := NotPlanned
		r, err := q.CloseIssue(ctx, store.CloseIssueParams{ProjectID: from.ID, Number: int32(number), CloseReason: &reason, ClosedBy: &actor.Name})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // ya estaba cerrado
		}
		closed = &r
		return err
	})
	if err != nil {
		return res, err
	}
	res.Issue = fromRow(newRow)
	ctx = context.WithoutCancel(ctx) // ya está transferido: el cierre del origen se completa aunque quien lo pidió se vaya
	// Un fallo aquí no corta lo que sigue: un enlace que no se mudó aún sigue al issue al cerrar.
	if err := s.moveFixes(ctx, from, number, to, res.Issue.Number); err != nil {
		slog.Warn("issues: no se pudieron mudar los `fixes` pendientes", "proyecto", from.Slug, "issue", number, "destino", to.Slug, "nuevo", res.Issue.Number, "error", err)
	}

	// Lo que sigue es el rastro: el traslado ya está guardado, así que un fallo se anota y no corta lo demás.
	dstSub := Subject(to, res.Issue.Number)
	left := func(what string, err error) {
		if err != nil {
			slog.Warn("issues: el traslado quedó sin "+what, "proyecto", from.Slug, "issue", number, "destino", to.Slug, "nuevo", res.Issue.Number, "error", err)
		}
	}
	// Las relaciones van antes de los avisos del cierre: un bloqueador que se muda no debe avisar de que sus bloqueados quedaron libres.
	res.Released, err = s.moveRelations(ctx, from, number, to, res.Issue.Number, actor)
	left("mudar las relaciones", err)
	in := map[string]any{"project": from.Slug, "n": number}
	if len(res.Released) > 0 {
		in["released"] = res.Released
	}
	if len(res.LostLabels) > 0 {
		in["labels_lost"] = res.LostLabels
	}
	if res.LostMilestone != "" {
		in["milestone_lost"] = res.LostMilestone
	}
	left("anotar la llegada", s.conv.RecordEvent(ctx, dstSub, actor, "transferred_in", in))
	if closed != nil {
		left("el rastro del cierre", s.afterClose(ctx, from, fromRow(*closed), actor, map[string]any{"reason": NotPlanned}, landRef{}))
	}
	// El cierre de arriba todavía informa a quien seguía el original; después las suscripciones ya solo viven en el destino.
	// Antes de borrar las del origen: «cada comentario» se muda con la suscripción.
	if err := s.conv.CopyEveryComment(ctx, srcSub, dstSub); err != nil {
		left("mudar «cada comentario»", err)
	} else {
		left("soltar las suscripciones del original", s.q.DeleteIssueSubscriptions(ctx, store.DeleteIssueSubscriptionsParams{ProjectID: from.ID, SubjectKey: srcSub.Key}))
	}
	left("anotar la salida", s.conv.RecordEvent(ctx, srcSub, actor, "transferred_out", map[string]any{"project": to.Slug, "n": res.Issue.Number}))
	if s.OnOpen != nil {
		if opened, err := s.Load(context.WithoutCancel(ctx), to, res.Issue.Number); err == nil {
			s.OnOpen(ctx, to, actor, opened)
		}
	}
	return res, nil
}

// moveFixes lleva al issue nuevo los `fixes` que aún no han cerrado el original: así salen en su ficha, «Cerrar sin esperar
// las pruebas» los ata y revertirlos lo reabre. Vale el permiso de quien entró el cambio, mirado en el destino como al leer el
// land (scanLand): sin él, allí queda como mención. El original se queda con una mención.
func (s *Service) moveFixes(ctx context.Context, from conv.Project, number int, to conv.Project, newNumber int) error {
	links, err := s.q.ListIssueLandLinks(ctx, store.ListIssueLandLinksParams{IssueProjectID: from.ID, IssueNumber: int32(number)})
	if err != nil {
		return err
	}
	for _, l := range links {
		if l.Rel != "fixes" || l.State != "pending" {
			continue
		}
		may, err := s.mayClose(ctx, l.ProjectID, uint64(l.Tx), to.ID)
		if err != nil {
			return err
		}
		rel, why := "fixes", ""
		switch may {
		case no:
			rel, why = "refs", SinPermiso
		case unproven:
			rel, why = "refs", DeGit
		}
		if err := s.q.InsertIssueLandLink(ctx, store.InsertIssueLandLinkParams{ProjectID: l.ProjectID, IssueProjectID: to.ID,
			IssueNumber: int32(newNumber), Tx: l.Tx, Rel: rel, CloseWhen: l.CloseWhen, NotClosed: why}); err != nil {
			return err
		}
		if err := s.q.DemoteFixLink(ctx, store.DemoteFixLinkParams{ProjectID: l.ProjectID, IssueProjectID: from.ID,
			IssueNumber: int32(number), Tx: l.Tx, NotClosed: ""}); err != nil {
			return err
		}
	}
	return nil
}

// hiddenOf son los ocultos por moderación de una conversación, por comentario. Un comentario oculto no se copia (el destino lo
// enseñaría); una descripción oculta llega oculta.
func hiddenOf(mods []store.ConvModeration) map[uuid.UUID]store.ConvModeration {
	out := map[uuid.UUID]store.ConvModeration{}
	for _, m := range mods {
		if m.Kind == "hidden" && m.CommentID != nil {
			out[*m.CommentID] = m
		}
	}
	return out
}

func isHidden(hidden map[uuid.UUID]store.ConvModeration, id uuid.UUID) bool {
	_, ok := hidden[id]
	return ok
}

// carry lleva un texto de un proyecto a otro: sus `#12` y `@7` sin proyecto pasan a nombrar el de origen (`origen#12`), para que
// sigan apuntando a lo mismo.
func carry(ctx context.Context, body, fromSlug string) (string, error) {
	out, err := md.Qualify(ctx, body, fromSlug)
	if err != nil {
		return "", err
	}
	return trimImported(out), nil
}

// keepBorrowed arregla en los textos que viajan lo que nombran y publicó uno que se queda (la cita de un comentario de un cambio
// o de otro issue): con la ruta relativa se buscaría en el destino, donde no está. Pasa a nombrar la del origen, que se lee
// con los permisos del origen. Solo si el origen es público: el destino no puede llegar a nombrar un proyecto que no se ve.
func (s *Service) keepBorrowed(ctx context.Context, from conv.Project, carried map[uuid.UUID]string) error {
	ids := make([]uuid.UUID, 0, len(carried))
	named := false
	for id, body := range carried {
		ids = append(ids, id)
		named = named || len(conv.ImageRefs(body)) > 0 || len(conv.FileRefs(body)) > 0
	}
	if !named {
		return nil
	}
	if row, err := s.q.GetProjectByID(ctx, from.ID); err != nil || row.Visibility != "public" {
		return err
	}
	rows, err := s.q.ExportIssueImages(ctx, store.ExportIssueImagesParams{ProjectID: from.ID, CommentIds: ids})
	if err != nil {
		return err
	}
	moves := map[uuid.UUID]bool{}
	for _, r := range rows {
		moves[r.ID] = true
	}
	origin := "](/" + from.OrgSlug + "/" + from.Slug + "/issues/"
	for id, body := range carried {
		var paths []string
		for _, x := range conv.ImageRefs(body) {
			if !moves[x] {
				paths = append(paths, conv.IssueImagePath(x))
			}
		}
		for _, x := range conv.FileRefs(body) {
			if !moves[x] {
				paths = append(paths, conv.IssueFilePath(x))
			}
		}
		for _, p := range paths {
			body = strings.ReplaceAll(body, "]("+p, origin+p)
		}
		carried[id] = body
	}
	return nil
}

// Redact quita de los eventos de una conversación lo que quien mira no puede leer: el proyecto (y el @N) de un land de otro
// proyecto que cerró o reabrió el issue, y el otro proyecto de una transferencia. Un evento así queda con `hidden` = true.
// Si no lee a donde se fue el issue, tampoco los títulos que tuvo.
func (s *Service) Redact(ctx context.Context, p conv.Project, entries []conv.Entry) {
	known := map[string]bool{}
	readable := func(slug string) bool {
		if v, ok := known[slug]; ok {
			return v
		}
		ok := false
		if row, err := s.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: p.OrgID, Slug: slug}); err == nil {
			ok = conv.CanRead(ctx, p.ID, row.ID)
		}
		known[slug] = ok
		return ok
	}
	gone := false // se transfirió a un proyecto que quien mira no lee
	for i := range entries {
		e := entries[i].Event
		if e == nil {
			continue
		}
		switch e.Kind {
		case "closed", "reopened", "transferred_in", "transferred_out":
		default:
			continue
		}
		slug, _ := e.Data["project"].(string)
		if slug == "" || slug == p.Slug || readable(slug) {
			continue
		}
		for _, k := range []string{"project", "tx", "revert", "n", "labels_lost", "milestone_lost", "released"} {
			delete(e.Data, k)
		}
		e.Data["hidden"] = true
		gone = gone || e.Kind == "transferred_out"
	}
	if !gone {
		return
	}
	for i := range entries {
		if e := entries[i].Event; e != nil && e.Kind == "renamed" {
			conv.ForgetTitles(e.Data)
		}
	}
}
