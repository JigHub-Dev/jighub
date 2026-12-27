package conv

// Documentos: un texto largo con versiones que no es una conversación, las páginas de la wiki (internal/wiki). El texto es la
// descripción de su sujeto, así que el historial, la moderación, la papelera, la eliminación (D111) y la cuota son los de
// aquí. Solo los escribe su servicio: los caminos genéricos de edición los rechaza su tipo (Kind.Guard).

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// WikiKind es el tipo de sujeto de una página de la wiki; su clave es el número de la página en el proyecto.
const WikiKind = "wiki"

// DocMax es lo más que mide un documento.
const DocMax = 256 << 10

// ErrDoc es lo que responde un camino genérico de edición ante una página de la wiki.
var ErrDoc = idioma.NuevoError(textos.IssuesDConvDesdeWiki)

func wikiKind() Kind {
	page := func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (store.WikiPage, error) {
		n, err := strconv.ParseInt(key, 10, 32)
		if err != nil {
			return store.WikiPage{}, pgx.ErrNoRows
		}
		return q.GetWikiPageByNumber(ctx, store.GetWikiPageByNumberParams{ProjectID: projectID, Number: int32(n)})
	}
	return Kind{
		Name:  WikiKind,
		Label: "página de la wiki",
		Ref:   func(key string) string { return "la página " + key + " de la wiki" },
		Path:  func(key string) string { return "/wiki/-/p/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			_, err := page(ctx, q, projectID, key)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return err == nil, err
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			p, err := page(ctx, q, projectID, key)
			if err != nil {
				return ""
			}
			return p.Title
		},
		Guard: func(context.Context, Subject, Actor, bool) error { return ErrDoc },
	}
}

// DocTx corre f en una transacción con las mismas garantías que las escrituras de la conversación.
func (s *Service) DocTx(ctx context.Context, f func(ctx context.Context, q *store.Queries) error) error {
	return s.inTx(ctx, f)
}

// PutDoc guarda, en la transacción de q (DocTx), una versión nueva del documento sub, cobrada a actor, y deja la anterior en
// el historial. Quien llama ya comprobó los permisos y, con la fila de la página bloqueada, que nadie escribió entretanto.
func (s *Service) PutDoc(ctx context.Context, q *store.Queries, sub Subject, actor Actor, body string) (store.ConvComment, error) {
	var none store.ConvComment
	if err := s.subjectOK(sub); err != nil {
		return none, err
	}
	if sub.Kind != WikiKind || !actor.valid() {
		return none, ErrBadSubject
	}
	if len(body) > DocMax {
		return none, ErrTooLong
	}
	if body == "" { // una versión vacía no dejaría la anterior en el historial la próxima vez
		return none, ErrEmpty
	}
	d, err := q.EnsureDescription(ctx, store.EnsureDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return none, err
	}
	if d.DeletedAt.Valid {
		return none, ErrNotFound
	}
	if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteComment, len(body)); err != nil {
		return none, err
	}
	if d.Body != "" {
		if err := s.keepVersion(ctx, q, d, actor, body); err != nil {
			return none, err
		}
	}
	saved, err := q.UpdateDescription(ctx, store.UpdateDescriptionParams{ID: d.ID, Body: body, AuthorKind: actor.Kind, AuthorID: actor.UserID, AuthorName: actor.Name})
	if err != nil {
		return none, err
	}
	return saved, s.event(ctx, q, sub, actor, "described", map[string]any{"first": d.Body == ""})
}

// RetireDoc manda a la papelera, en la transacción de q, el texto de un documento. byAuthor: lo borra quien lo escribió;
// solo eso lo elimina después el barrido, lo demás pide dos personas.
func (s *Service) RetireDoc(ctx context.Context, q *store.Queries, comment uuid.UUID, actor Actor, byAuthor bool) error {
	old, err := q.LockComment(ctx, comment)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (old.DeletedAt.Valid || old.SubjectKind != WikiKind) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !s.PurgeEnabled {
		if err := s.releaseComment(ctx, q, old); err != nil {
			return err
		}
	} else if old.AuthorID != nil {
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
	return q.SetDeletedByAuthor(ctx, store.SetDeletedByAuthorParams{ID: old.ID, ByAuthor: byAuthor})
}

// RestoreDoc saca de la papelera, en la transacción de q, el texto de un documento que no se ha eliminado, y deja la cuota
// como estaba antes de borrarlo. Quien llama ya comprobó que se puede.
func (s *Service) RestoreDoc(ctx context.Context, q *store.Queries, comment uuid.UUID) error {
	old, err := q.LockComment(ctx, comment)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!old.DeletedAt.Valid || old.PurgedAt.Valid || old.SubjectKind != WikiKind || old.Body == "") {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := q.DeleteRemovalRevision(ctx, old.ID); err != nil {
		return err
	}
	// Con held_bytes sigue contando; sin él la cuota volvió al borrar y hay que sumarlo otra vez.
	if old.HeldBytes == nil && old.AuthorID != nil {
		n, err := heldBytes(ctx, q, old)
		if err != nil {
			return err
		}
		if err := s.StoredIn(ctx, q, old.ProjectID, n); err != nil {
			return err
		}
	}
	rows, err := q.UndeleteDocComment(ctx, old.ID)
	if err == nil && rows != 1 {
		return ErrNotFound
	}
	return err
}
