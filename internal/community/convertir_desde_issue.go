package community

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Convertir un issue en discusión y cambiar la categoría de una discusión (docs/COMUNIDAD-WEB.md). Que quien lo pide mantiene
// el proyecto lo comprueba la web.

var errSourceIssueChanged = userError("el issue cambió mientras se convertía: revísalo y vuelve a intentarlo")

// IssueSource es lo de un issue de lo que sale la discusión. De una descripción oculta o borrada el texto no sale: lo oculto no
// se copia a otro sitio, tampoco quien modera. La descripción queda bloqueada hasta que acabe la transacción de q.
func (s *Service) IssueSource(ctx context.Context, q store.Querier, projectID uuid.UUID, number int32) (IssueText, error) {
	if q == nil {
		q = s.q
	}
	i, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: projectID, Number: number})
	if errors.Is(err, pgx.ErrNoRows) {
		return IssueText{}, ErrNotFound
	} else if err != nil {
		return IssueText{}, err
	}
	out := IssueText{Title: i.Title, AuthorName: i.AuthorName}
	c, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: projectID, SubjectKind: "issue", SubjectKey: strconv.Itoa(int(number))})
	if err != nil {
		return out, err
	}
	_, err = q.GetConvHidden(ctx, &c.ID)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	if !c.DeletedAt.Valid {
		out.Body = strings.TrimSpace(c.Body)
	}
	return out, nil
}

// movableTo dice por qué una discusión no puede estar en la categoría cat (nil: puede). poll: tiene opciones de encuesta;
// authorMaintains: quien figura como autor mantiene el proyecto.
func movableTo(cat store.DiscussionCategory, poll, authorMaintains bool) error {
	switch {
	case cat.Archived:
		return userError("esa categoría está archivada: elige otra")
	case RequiresPoll(cat) && !poll:
		return userError("«" + cat.Name + "» solo lleva discusiones con opciones para votar: elige otra categoría")
	case cat.Kind == CatAnnouncement && !authorMaintains:
		return userError("los anuncios los abre quien mantiene el proyecto: elige otra categoría")
	}
	return nil
}

// FromIssue es lo que pide convertir un issue en discusión.
type FromIssue struct {
	Project  store.Project
	Author   store.User // quien convierte: figura como autor, como en el issue que sale de una discusión
	Category string     // slug
	Number   int32      // del issue
	// Want es el texto con el que se armó la discusión, leído antes de la transacción: si cambió, no se abre nada.
	Want IssueText
	// Locked: la conversación del issue estaba bloqueada y la discusión nace bloqueada.
	Locked    bool
	BodyBytes int
}

// OpenFromIssue abre la discusión de un issue en la transacción de q, que ya tiene bloqueada la fila del issue. El texto lo
// escribe quien llama en la misma transacción. Un issue no se convierte en anuncio: el texto ajeno saldría en el inicio como
// anuncio del proyecto.
func (s *Service) OpenFromIssue(ctx context.Context, q *store.Queries, in FromIssue) (store.Discussion, error) {
	var none store.Discussion
	if !in.Project.DiscussionsOn {
		return none, userError("este proyecto tiene las discusiones apagadas")
	}
	if in.Project.DiscussionsReadOnly {
		return none, userError("las discusiones de este proyecto están en solo lectura")
	}
	now, err := s.IssueSource(ctx, q, in.Project.ID, in.Number)
	if err != nil {
		return none, err
	}
	if now != in.Want {
		return none, errSourceIssueChanged
	}
	title := strings.TrimSpace(now.Title)
	if n := utf8.RuneCountInString(title); n < 3 || n > 200 {
		return none, userError("el título de una discusión lleva entre 3 y 200 caracteres: cambia el del issue antes de convertirlo")
	}
	cat, err := q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: in.Project.ID, Slug: in.Category})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, userError("elige una categoría para la discusión")
	} else if err != nil {
		return none, err
	}
	if cat.Kind == CatAnnouncement {
		return none, userError("un issue no se convierte en anuncio: elige otra categoría")
	}
	if err := movableTo(cat, false, true); err != nil {
		return none, err
	}
	// Si la conversión se deshizo, se reusa aquella discusión: se devuelve con FromIssueUndone puesto para que quien llama
	// no vuelva a escribir su texto.
	prev, err := q.DiscussionFromIssue(ctx, store.DiscussionFromIssueParams{ProjectID: in.Project.ID, Issue: in.Number})
	if err == nil && prev.FromIssueUndone {
		if prev.Hidden {
			return none, userError("la discusión de la conversión anterior está oculta: no se puede volver a convertir")
		}
		if prev.AnswerCommentID != nil && cat.Kind != CatQuestion {
			return none, userError("la discusión anterior tiene una respuesta marcada: elige una categoría de preguntas")
		}
		if err := q.RedoDiscussionFromIssue(ctx, store.RedoDiscussionFromIssueParams{ID: prev.ID, CategoryID: cat.ID, Locked: in.Locked}); err != nil {
			return none, err
		}
		prev.CategoryID, prev.Locked = cat.ID, prev.Locked || in.Locked
		return prev, nil
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, err
	}
	if s.Meter != nil {
		// Convertir es de quien mantiene: el tope de abiertas del autor no frena mover lo que ya estaba abierto como issue.
		if err := s.Meter.Charge(conv.Moving(ctx), q, in.Project.ID, in.Author.ID, conv.WriteDiscussion, len(title)+in.BodyBytes); err != nil {
			return none, err
		}
	}
	if err := q.LockDiscussionNumbers(ctx, in.Project.ID.String()); err != nil {
		return none, err
	}
	n, err := q.NextDiscussionNumber(ctx, in.Project.ID)
	if err != nil {
		return none, err
	}
	d, err := q.CreateDiscussion(ctx, store.CreateDiscussionParams{
		ProjectID: in.Project.ID, Number: n, CategoryID: cat.ID, Title: title, AuthorID: &in.Author.ID, AuthorName: in.Author.Handle,
	})
	if err != nil {
		return none, err
	}
	if err := q.SetDiscussionFromIssue(ctx, store.SetDiscussionFromIssueParams{ID: d.ID, Issue: in.Number, Locked: in.Locked}); err != nil {
		return none, err
	}
	d.FromIssue, d.Locked = &in.Number, in.Locked
	if err := CopyLabels(ctx, q, in.Project.ID, "issue", in.Number, "discussion", d.Number, in.Author.Handle); err != nil {
		return none, err
	}
	return d, nil
}

// CopyLabels pone en el destino las etiquetas que lleva el origen (un issue o una discusión), en la transacción de q: al
// convertir, pasan con el texto. El origen las conserva.
func CopyLabels(ctx context.Context, q store.Querier, projectID uuid.UUID, fromKind string, from int32, toKind string, to int32, by string) error {
	rows, err := q.LabelsForSubjects(ctx, store.LabelsForSubjectsParams{ProjectID: projectID, SubjectKind: fromKind, Column3: []string{strconv.Itoa(int(from))}})
	if err != nil {
		return err
	}
	for _, l := range rows {
		if _, err := q.ApplyLabel(ctx, store.ApplyLabelParams{LabelID: l.ID, ProjectID: projectID, SubjectKind: toKind, SubjectKey: strconv.Itoa(int(to)), AppliedBy: by}); err != nil {
			return err
		}
	}
	return nil
}

// ChangeCategory pasa la discusión a la categoría slug, con su fila bloqueada. authorMaintains: quien la abrió mantiene el
// proyecto (la web lo mira antes: la autoría no cambia). Rechaza lo que dejaría una discusión que no se podría haber abierto
// así, o una respuesta marcada fuera de las preguntas. Devuelve las categorías de antes y de ahora.
func (s *Service) ChangeCategory(ctx context.Context, projectID uuid.UUID, number int32, slug string, authorMaintains bool) (from, to store.DiscussionCategory, err error) {
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		d, err := q.LockDiscussionRow(ctx, store.LockDiscussionRowParams{ProjectID: projectID, Number: number})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if from, err = q.GetDiscussionCategoryByID(ctx, d.CategoryID); err != nil {
			return err
		}
		to, err = q.GetDiscussionCategory(ctx, store.GetDiscussionCategoryParams{ProjectID: projectID, Slug: slug})
		if errors.Is(err, pgx.ErrNoRows) {
			return userError("esa categoría no existe")
		} else if err != nil {
			return err
		}
		if to.ID == from.ID {
			return userError("la discusión ya está en esa categoría")
		}
		if err := movableTo(to, d.Poll, authorMaintains); err != nil {
			return err
		}
		if d.AnswerCommentID != nil && to.Kind != CatQuestion {
			return userError("tiene una respuesta marcada: quita la marca antes de sacarla de las preguntas")
		}
		return q.SetDiscussionCategory(ctx, store.SetDiscussionCategoryParams{ID: d.ID, CategoryID: to.ID})
	})
	return from, to, err
}
