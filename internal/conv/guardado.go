package conv

// Lo que la moderación guarda de un texto (DECISIONES D28): es la prueba, y quien lo escribió no la destruye. La regla se lee
// en un solo sitio (holdingOf) y la usan quién puede eliminar, el vaciado, el barrido y la poda del historial.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/store"
)

// unticked iguala las casillas de un texto: marcar una no cambia lo que dice.
var unticked = strings.NewReplacer("[x]", "[ ]", "[X]", "[ ]")

// Owners son quienes cuentan como quien escribió un texto al decidir si un cambio es moderación: la cuenta autora, quien
// responde por ella si es un agente, quien pide eliminar cuando es quien escribió, y los agentes de cualquiera de ellos.
type Owners struct {
	q     store.Querier
	ids   []uuid.UUID
	names []string
}

// NewOwners arma los Owners de un texto firmado por (author, name). extra es quien pide eliminar y escribió el texto, o
// uuid.Nil.
func NewOwners(ctx context.Context, q store.Querier, author *uuid.UUID, name string, extra uuid.UUID) (Owners, error) {
	o := Owners{q: q}
	if name != "" {
		o.names = []string{name}
	}
	for _, id := range []*uuid.UUID{author, &extra} {
		if id == nil || *id == uuid.Nil {
			continue
		}
		u, err := q.GetUser(ctx, *id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return o, err
		}
		o.ids, o.names = append(o.ids, u.ID), append(o.names, u.Handle)
		if u.Kind == "agent" && u.ResponsibleUserID != nil {
			o.ids = append(o.ids, *u.ResponsibleUserID)
		}
	}
	return o, nil
}

// Has dice si el cambio firmado por (id, name) es de quien escribió. id es nil donde solo consta el nombre.
func (o Owners) Has(ctx context.Context, id *uuid.UUID, name string) (bool, error) {
	var u store.User
	var err error
	switch {
	case id != nil:
		if slices.Contains(o.ids, *id) {
			return true, nil
		}
		u, err = o.q.GetUser(ctx, *id)
	case slices.Contains(o.names, name):
		return true, nil
	default:
		u, err = antes.User(ctx, o.q, name)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.Contains(o.ids, u.ID) || u.Kind == "agent" && u.ResponsibleUserID != nil && slices.Contains(o.ids, *u.ResponsibleUserID), nil
}

// ownersOf son los Owners de c; los de una descripción son los de quien abrió el issue, la discusión o la propuesta.
func (s *Service) ownersOf(ctx context.Context, q store.Querier, c store.ConvComment, extra uuid.UUID) (Owners, error) {
	if c.Role == "description" {
		return NewOwners(ctx, q, s.creator(ctx, c.ProjectID, c.SubjectKind, c.SubjectKey), "", extra)
	}
	return NewOwners(ctx, q, c.AuthorID, c.AuthorName, extra)
}

// moderations son la primera y la última versión que reemplazó otra persona (0: ninguna), es decir, lo que había antes de que
// la moderación lo tocara, y cuándo fue la última. Marcar una casilla (Minor) no es moderar.
func moderations(ctx context.Context, versions []store.ConvRevision, own Owners) (first, last int64, at time.Time, err error) {
	for _, r := range versions {
		if r.Action != "edit" || r.Minor {
			continue
		}
		mine, err := own.Has(ctx, r.ByID, r.ByName)
		if err != nil {
			return 0, 0, at, err
		}
		if !mine {
			if first == 0 {
				first = r.ID
			}
			last, at = r.ID, r.At.Time
		}
	}
	return first, last, at, nil
}

// RemovedByModeration dice si c está borrado y no consta que lo borrara quien lo escribió. El original de un traslado no
// cuenta: lo que decide es su copia.
func RemovedByModeration(c store.ConvComment) bool {
	return c.DeletedAt.Valid && c.MovedTo == nil && (c.DeletedByAuthor == nil || !*c.DeletedByAuthor)
}

// isHidden dice si c está oculto: él, o la discusión en la que está.
func isHidden(ctx context.Context, q store.Querier, c store.ConvComment) (bool, error) {
	_, err := q.GetConvHidden(ctx, &c.ID)
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	n, err := strconv.ParseInt(c.SubjectKey, 10, 32)
	if c.SubjectKind != "discussion" || err != nil {
		return false, nil
	}
	d, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: c.ProjectID, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return d.Hidden, err
}

// holding es lo que la moderación guarda de un texto y sus traslados.
type holding struct {
	reported, hidden bool
	removedAt        time.Time // el último borrado de moderación que sigue guardado
	editedAt         time.Time // la última edición de moderación
	editedFrom       int64     // la primera versión del texto preguntado que reemplazó la moderación, y la última:
	editedUpTo       int64     // las de hasta esta son las de antes de moderarlo
}

// held es lo que MayPurge entiende por guardado: reportado, oculto o borrado por moderación.
func (h holding) held() bool {
	return h.reported || h.hidden || !h.removedAt.IsZero()
}

func (h holding) any() bool {
	return h.held() || !h.editedAt.IsZero()
}

// againstSweep: lo reportado y lo oculto, mientras sigan así; lo borrado o editado, hasta que venza el plazo desde since.
func (h holding) againstSweep(since time.Time) bool {
	return h.reported || h.hidden || !h.removedAt.Before(since) || !h.editedAt.Before(since)
}

// removedByWriter dice si x es una página de la wiki que borró uno de quienes la escribieron. Lo escrito entre varios no es «de
// quien lo borra» (deleted_by_author es falso: el barrido no lo toca y eliminarlo pide una segunda persona), pero borrarlo
// tampoco es moderación: sin esto, ninguno de los dos podría eliminarlo nunca. Lo que borra alguien de fuera, sí se guarda.
func (s *Service) removedByWriter(ctx context.Context, q store.Querier, chain []store.ConvComment, x store.ConvComment) (bool, error) {
	if x.SubjectKind != WikiKind || x.DeletedByAuthor == nil || x.DeletedBy == nil {
		return false, nil
	}
	u, err := antes.User(ctx, q, *x.DeletedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, in, err := s.wroteInto(ctx, q, chain, x, u.ID)
	return in, err
}

// holdingOf mira la cadena de traslados de self. writer es quien pide eliminar y escribió el texto, o uuid.Nil.
func (s *Service) holdingOf(ctx context.Context, q store.Querier, chain []store.ConvComment, self, writer uuid.UUID) (holding, error) {
	var h holding
	for _, x := range chain {
		open, err := hasOpenReport(ctx, q, x)
		if err != nil {
			return h, err
		}
		hidden, err := isHidden(ctx, q, x)
		if err != nil {
			return h, err
		}
		h.reported, h.hidden = h.reported || open, h.hidden || hidden
		if !x.PurgedAt.Valid && RemovedByModeration(x) && x.DeletedAt.Time.After(h.removedAt) {
			ours, err := s.removedByWriter(ctx, q, chain, x)
			if err != nil {
				return h, err
			}
			if !ours {
				h.removedAt = x.DeletedAt.Time
			}
		}
		if !x.EditedAt.Valid {
			continue
		}
		versions, err := q.ListRevisions(ctx, x.ID)
		if err != nil {
			return h, err
		}
		own, err := s.ownersOf(ctx, q, x, writer)
		if err != nil {
			return h, err
		}
		first, last, at, err := moderations(ctx, versions, own)
		if err != nil {
			return h, err
		}
		if x.ID == self {
			h.editedFrom, h.editedUpTo = first, last
		}
		if at.After(h.editedAt) {
			h.editedAt = at
		}
	}
	return h, nil
}

// heldFromSweep dice si el barrido tiene que dejar el comentario id: la moderación guarda algo de él o de sus traslados.
func (s *Service) heldFromSweep(ctx context.Context, id uuid.UUID, since time.Time) (bool, error) {
	chain, err := s.q.CommentChain(ctx, id)
	if err != nil {
		return false, err
	}
	h, err := s.holdingOf(ctx, s.q, chain, id, uuid.Nil)
	return h.againstSweep(since), err
}

// forward son el comentario id y las copias a las que fue trasladado.
func forward(chain []store.ConvComment, id uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{id}
	for i := 0; i < len(out); i++ {
		for _, x := range chain {
			if x.ID == out[i] && x.MovedTo != nil && !slices.Contains(out, *x.MovedTo) {
				out = append(out, *x.MovedTo)
			}
		}
	}
	return out
}
