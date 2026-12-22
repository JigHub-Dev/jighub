package conv

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/md"
	"jighub/internal/store"
)

// Convertir una casilla de una descripción en un sub-issue (docs/diseno/CASILLA-A-SUB-ISSUE.md). Aquí va lo del texto: leer la
// casilla que la persona vio y ponerle delante el «#N» del issue nuevo, en la transacción que lo crea (issues.ConvertTask).

// ErrTaskFixed: la casilla ya está marcada, ya empieza por un issue, no tiene texto o el texto está oculto.
var ErrTaskFixed = errors.New("esa casilla no se puede convertir: tiene que estar sin marcar, con texto a la vista y sin un #número delante")

// TaskDraft es una casilla de una descripción a punto de volverse sub-issue.
type TaskDraft struct {
	// Title es la primera línea de la casilla tal como se ve: el título del issue.
	Title  string
	id     uuid.UUID
	n, rev int
	refs   *reading
}

// PrepareTask lee, antes de abrir la transacción, la casilla número n de la descripción tal como la vio quien pide: rev es la
// revisión que tenía delante, y si ya es otra devuelve ErrStale sin tocar nada.
func (s *Service) PrepareTask(ctx context.Context, sub Subject, n, rev int) (TaskDraft, error) {
	var t TaskDraft
	if err := s.subjectOK(sub); err != nil {
		return t, err
	}
	if err := s.Writable(ctx, sub); err != nil {
		return t, err
	}
	d, err := s.q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrBadTask
	} else if err != nil {
		return t, err
	}
	if d.DeletedAt.Valid || d.Body == "" {
		return t, ErrBadTask
	}
	if int(d.Rev) != rev {
		return t, ErrStale
	}
	// Lo oculto por moderación no se vuelve título de nada, tampoco para quien modera: un título lo ve todo el mundo.
	if hidden, err := s.IsHidden(ctx, d.ID); err != nil {
		return t, err
	} else if hidden {
		return t, ErrTaskFixed
	}
	tasks, err := md.TaskList(ctx, []byte(d.Body))
	if err != nil {
		return t, err
	}
	if n < 1 || n > len(tasks) {
		return t, ErrBadTask
	}
	task := tasks[n-1]
	if task.Checked || task.Item != 0 || task.Title == "" {
		return t, ErrTaskFixed
	}
	refs, err := read(ctx)
	if err == nil {
		err = refs.before(d.Body)
	}
	if err != nil {
		return t, err
	}
	return TaskDraft{Title: task.Title, id: d.ID, n: n, rev: rev, refs: refs}, nil
}

// LockTask bloquea la descripción en la transacción de q antes de crear nada: mira la regla del sujeto (WithGuard) y que el texto
// siga siendo el que se leyó y siga a la vista.
func (s *Service) LockTask(ctx context.Context, q store.Querier, t TaskDraft) error {
	_, err := lockedTask(ctx, q, t)
	return err
}

func lockedTask(ctx context.Context, q store.Querier, t TaskDraft) (store.ConvComment, error) {
	if err := guarded(ctx, q); err != nil {
		return store.ConvComment{}, err
	}
	c, err := q.LockComment(ctx, t.id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrBadTask
	} else if err != nil {
		return c, err
	}
	if c.DeletedAt.Valid || c.Body == "" {
		return c, ErrBadTask
	}
	if int(c.Rev) != t.rev {
		return c, ErrStale
	}
	if _, err := q.GetConvHidden(ctx, &t.id); err == nil {
		return c, ErrTaskFixed
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	return c, nil
}

// LinkTask pone «#number» delante del texto de la casilla, en la transacción que acaba de crear ese issue, y lo guarda como
// cualquier edición: con su versión anterior en el historial.
func (s *Service) LinkTask(ctx context.Context, q *store.Queries, t TaskDraft, actor Actor, number int) error {
	old, err := lockedTask(ctx, q, t)
	if err != nil {
		return err
	}
	body, err := md.LinkTask(ctx, old.Body, t.n, number)
	if errors.Is(err, md.ErrNoTask) {
		return ErrBadTask
	} else if err != nil {
		return err
	}
	if len(body) > MaxBody {
		return ErrTooLong
	}
	_, err = s.applyEdit(ctx, q, old, actor, body, t.refs)
	return err
}
