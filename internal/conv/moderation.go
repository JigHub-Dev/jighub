package conv

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Moderación de una conversación (COMUNIDAD §6.8): ocultar un comentario con su motivo y bloquear el hilo de un sujeto. Como el resto
// del módulo, no decide permisos: quien llama ya comprobó que la persona modera. Ocultar no borra nada; quien modera ve el texto y
// puede restaurarlo, y el resto solo ve que hubo un comentario oculto.

// ErrLocked: el hilo está bloqueado y quien comenta no modera.
var ErrLocked = idioma.NuevoError(textos.IssuesDConvBloqueada)

// ErrReadOnly: la wiki o las discusiones del proyecto están en solo lectura. Para quien ya trata ErrLocked, es lo mismo.
var ErrReadOnly error = readOnly{}

type readOnly struct{}

func (readOnly) Error() string        { return textos.IssuesDConvSoloLectura.En(idioma.ES) }
func (readOnly) Texto() idioma.Texto  { return textos.IssuesDConvSoloLectura }
func (readOnly) Is(target error) bool { return target == ErrLocked }

// checkReadOnly frena lo que escribe en una discusión o en la wiki de un proyecto que las tiene en solo lectura. Aquí no
// hay excepción para quien modera.
func (s *Service) checkReadOnly(ctx context.Context, sub Subject) error {
	var sec secciones.Section
	switch sub.Kind {
	case "discussion":
		sec = secciones.Discussions
	case WikiKind:
		sec = secciones.Wiki
	default:
		return nil
	}
	p, err := s.q.GetProjectByID(ctx, sub.Project.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if secciones.ReadOnly(p, sec) {
		return ErrReadOnly
	}
	return nil
}

// ErrBadReason: el motivo no es de la lista.
var ErrBadReason = idioma.NuevoError(textos.IssuesDConvMotivoRaro)

// Reason es un motivo para ocultar un comentario o bloquear un hilo.
type Reason struct{ Key, Label string }

// HideReasons son los motivos para ocultar un comentario, como en GitHub.
var HideReasons = []Reason{
	{"spam", textos.IssuesDConvMotivoSpam.En(idioma.ES)},
	{"abuso", textos.IssuesDConvMotivoAbuso.En(idioma.ES)},
	{"fuera-de-tema", textos.IssuesDConvMotivoFueraTema.En(idioma.ES)},
	{"resuelto", textos.IssuesDConvMotivoResuelto.En(idioma.ES)},
}

// LockReasons son los motivos para bloquear un hilo. Vacío vale: se bloquea sin explicar.
var LockReasons = []Reason{
	{"", textos.IssuesDConvMotivoSinMotivo.En(idioma.ES)},
	{"acalorado", textos.IssuesDConvMotivoAcalorado.En(idioma.ES)},
	{"fuera-de-tema", textos.IssuesDConvMotivoFueraTema.En(idioma.ES)},
	{"resuelto", textos.IssuesDConvMotivoResuelto.En(idioma.ES)},
	{"ruido", textos.IssuesDConvMotivoRuido.En(idioma.ES)},
}

func inReasons(list []Reason, k string) bool {
	for _, r := range list {
		if r.Key == k {
			return true
		}
	}
	return false
}

// ReasonLabel es el nombre de un motivo (de ocultar o de bloquear).
func ReasonLabel(k string) string {
	for _, l := range [][]Reason{HideReasons, LockReasons} {
		for _, r := range l {
			if r.Key == k && k != "" {
				return r.Label
			}
		}
	}
	return ""
}

var reasonNames = map[string]idioma.Texto{
	"spam":          textos.IssuesDConvMotivoSpam,
	"abuso":         textos.IssuesDConvMotivoAbuso,
	"fuera-de-tema": textos.IssuesDConvMotivoFueraTema,
	"resuelto":      textos.IssuesDConvMotivoResuelto,
	"":              textos.IssuesDConvMotivoSinMotivo,
	"acalorado":     textos.IssuesDConvMotivoAcalorado,
	"ruido":         textos.IssuesDConvMotivoRuido,
}

// ReasonName es ReasonLabel en el idioma de ctx. La clave vacía es «sin motivo».
func ReasonName(ctx context.Context, k string) string {
	if t, ok := reasonNames[k]; ok {
		return t.T(ctx)
	}
	return ""
}

// Hidden dice que un comentario está oculto por moderación.
type Hidden struct {
	Reason string
	By     string
	At     time.Time
}

// Lock dice que el hilo de un sujeto está bloqueado.
type Lock struct {
	Reason string
	By     string
	At     time.Time
}

type moderatorKey struct{}

// WithModerator marca el contexto de quien modera el proyecto: puede comentar en un hilo bloqueado. Lo pone la capa web, que es
// la que sabe de permisos.
func WithModerator(ctx context.Context) context.Context {
	return context.WithValue(ctx, moderatorKey{}, true)
}

func isModerator(ctx context.Context) bool { v, _ := ctx.Value(moderatorKey{}).(bool); return v }

type guardKey struct{}

// WithGuard ata a la escritura una comprobación que corre dentro de su misma transacción, antes de escribir: si la regla de quién
// puede escribir mira otra fila, la bloquea ahí (issues.Service.RewriteGuard).
func WithGuard(ctx context.Context, guard func(context.Context, store.Querier) error) context.Context {
	return context.WithValue(ctx, guardKey{}, guard)
}

func guarded(ctx context.Context, q store.Querier) error {
	if g, ok := ctx.Value(guardKey{}).(func(context.Context, store.Querier) error); ok {
		return g(ctx, q)
	}
	return nil
}

// Writable dice si se puede escribir en el sujeto: en una conversación o un objeto bloqueado (Kind.Locked) solo quien el contexto
// marca con WithModerator (quien modera o hace triaje). Comentar, editar, marcar casillas, reescribir la descripción y revisar
// pasan por aquí; borrar lo propio, no.
func (s *Service) Writable(ctx context.Context, sub Subject) error {
	if err := s.checkReadOnly(ctx, sub); err != nil {
		return err
	}
	if isModerator(ctx) {
		return nil
	}
	if err := s.checkLocked(ctx, sub); err != nil {
		return err
	}
	if k, ok := s.KindOf(sub.Kind); ok && k.Locked != nil {
		locked, err := k.Locked(ctx, s.q, sub.Project.ID, sub.Key)
		if err != nil {
			return err
		}
		if locked {
			return ErrLocked
		}
	}
	return nil
}

func subjectOf(c store.ConvComment) Subject {
	return Subject{Project: Project{ID: c.ProjectID}, Kind: c.SubjectKind, Key: c.SubjectKey}
}

// HideComment oculta un comentario o una descripción: con las mismas reglas (ReadsText). changed dice si cambió algo (ocultar dos veces no hace nada); devuelve el comentario para que
// quien llama anote lo que corresponda (por ejemplo la reputación de quien lo escribió si el motivo es spam).
func (s *Service) HideComment(ctx context.Context, id uuid.UUID, actor Actor, reason string) (c store.ConvComment, changed bool, err error) {
	if !inReasons(HideReasons, reason) {
		return c, false, ErrBadReason
	}
	if !actor.valid() {
		return c, false, errors.New("conv: falta quién modera")
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var err error
		// La fila queda bloqueada: una eliminación en curso termina antes, y la que venga ya lo ve oculto.
		if c, err = q.LockComment(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		} else if c.PendingBy != nil {
			return ErrNotFound
		}
		chain, err := q.CommentChain(ctx, id)
		if err != nil {
			return err
		}
		// Si se trasladó, se oculta también donde se ve ahora.
		for _, x := range forward(chain, id) {
			row, err := q.LockComment(ctx, x)
			if err != nil {
				return err
			}
			if _, err = q.GetConvHidden(ctx, &x); err == nil {
				continue
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if _, err = q.InsertConvHidden(ctx, store.InsertConvHiddenParams{ProjectID: row.ProjectID, SubjectKind: row.SubjectKind, SubjectKey: row.SubjectKey, CommentID: &x, Reason: reason, ByID: actor.UserID, ByName: actor.Name}); err != nil {
				return err
			}
			changed = true
		}
		return nil
	})
	return c, changed, err
}

// ShowComment restaura un comentario oculto, con sus traslados, y devuelve cómo estaba (nil si no estaba oculto). by es quien lo
// restaura: si escribió en el texto y lo ocultó otra persona, no puede (ErrOwnRestore): restaurar y eliminar después sería
// deshacer solo lo que hizo otro (D111).
func (s *Service) ShowComment(ctx context.Context, id, by uuid.UUID) (*Hidden, error) {
	var prev *Hidden
	if by != uuid.Nil {
		if err := s.restorable(ctx, id, by); err != nil {
			return nil, err
		}
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		chain, err := q.CommentChain(ctx, id)
		if err != nil {
			return err
		}
		ids := []uuid.UUID{id}
		for _, x := range chain {
			if x.ID != id {
				ids = append(ids, x.ID)
			}
		}
		// El cerrojo de cada comentario va antes de tocar su moderación, con los originales primero como al eliminar.
		slices.SortStableFunc(ids, func(a, b uuid.UUID) int {
			return cmp.Compare(len(origins(chain, a)), len(origins(chain, b)))
		})
		for _, x := range ids {
			if _, err := q.LockComment(ctx, x); errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			h, err := q.GetConvHidden(ctx, &x)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := q.DeleteConvHidden(ctx, &x); err != nil {
				return err
			}
			if prev == nil {
				prev = &Hidden{Reason: h.Reason, By: h.ByName, At: h.CreatedAt.Time}
			}
		}
		return nil
	})
	return prev, err
}

// IsHidden dice si el comentario está oculto por moderación.
func (s *Service) IsHidden(ctx context.Context, id uuid.UUID) (bool, error) {
	_, err := s.q.GetConvHidden(ctx, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// LockSubject bloquea el hilo: desde ahora solo comenta quien modera. Registra el hecho en la línea de tiempo.
func (s *Service) LockSubject(ctx context.Context, sub Subject, actor Actor, reason string) error {
	if err := s.subjectOK(sub); err != nil {
		return err
	}
	if !inReasons(LockReasons, reason) {
		return ErrBadReason
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if _, err := q.InsertConvLock(ctx, store.InsertConvLockParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Reason: reason, ByID: actor.UserID, ByName: actor.Name}); err != nil {
			return err
		}
		return s.event(ctx, q, sub, actor, "locked", map[string]any{"reason": reason})
	})
	if err == nil {
		s.occurred(context.WithoutCancel(ctx), Occurrence{Subject: sub, Actor: actor, Kind: "locked", Data: map[string]any{"reason": reason}})
	}
	return err
}

// UnlockSubject abre el hilo otra vez. Dice si estaba bloqueado.
func (s *Service) UnlockSubject(ctx context.Context, sub Subject, actor Actor) (bool, error) {
	if err := s.subjectOK(sub); err != nil {
		return false, err
	}
	var was bool
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := q.DeleteConvLock(ctx, store.DeleteConvLockParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil || n == 0 {
			return err
		}
		was = true
		return s.event(ctx, q, sub, actor, "unlocked", nil)
	})
	if err == nil && was {
		s.occurred(context.WithoutCancel(ctx), Occurrence{Subject: sub, Actor: actor, Kind: "unlocked"})
	}
	return was, err
}

// LockOf dice si el hilo del sujeto está bloqueado (nil si no).
func (s *Service) LockOf(ctx context.Context, sub Subject) (*Lock, error) {
	r, err := s.q.GetConvLock(ctx, store.GetConvLockParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Lock{Reason: r.Reason, By: r.ByName, At: r.CreatedAt.Time}, nil
}

// checkLocked frena un comentario nuevo en un hilo bloqueado, salvo si quien lo escribe modera.
func (s *Service) checkLocked(ctx context.Context, sub Subject) error {
	if isModerator(ctx) {
		return nil
	}
	lk, err := s.LockOf(ctx, sub)
	if err != nil {
		return err
	}
	if lk != nil {
		return ErrLocked
	}
	return nil
}
