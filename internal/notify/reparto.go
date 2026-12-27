package notify

// Guardar y repartir. El evento y el trabajo que lo reparte se escriben en la misma transacción: si el proceso muere o el
// reparto falla, el trabajo lo repite. Cada paso deja su marca (event_marks) en la transacción que lo hace, así que repetirlo
// no duplica avisos, correos (salen de los avisos) ni webhooks. Sin cola (pruebas y herramientas sueltas) se reparte en el
// acto, con el mismo código.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

// Queue escribe, en la transacción tx del evento, el trabajo que lo reparte. Lo implementa jobs (River).
type Queue interface {
	EnqueueFanout(ctx context.Context, tx pgx.Tx, f Fanout) error
}

// Fanout es lo que el reparto necesita y la fila del evento no guarda.
type Fanout struct {
	EventID   int64       `json:"event_id"`
	ProjectID uuid.UUID   `json:"project_id"` // uuid.Nil: el evento no es de un proyecto
	Security  bool        `json:"security,omitempty"`
	Href      string      `json:"href,omitempty"`
	Targets   []uuid.UUID `json:"targets,omitempty"`
	Except    []uuid.UUID `json:"except,omitempty"`
	Coalesce  bool        `json:"coalesce,omitempty"`
	Resolves  Kind        `json:"resolves,omitempty"`
	// Wordings es Event.Wordings.
	Wordings map[idioma.Lengua]Wording `json:"wordings,omitempty"`
}

// DurableSink es un Sink que puede anotar su trabajo dentro de la transacción del reparto (ctx la lleva): si falla, no queda
// nada a medias y se repite entero.
type DurableSink interface {
	Record(ctx context.Context, ev store.Event) error
}

const (
	markSettled = "cerrado" // el asunto se cerró antes de repartirlo
	markSink    = "eventos" // ya salió hacia los webhooks
)

// SetOutbox hace durable el reparto: cada evento se guarda junto con su trabajo. Hay que llamarlo antes de publicar.
func (h *Hub) SetOutbox(pool *pgxpool.Pool, q Queue) { h.pool, h.queue = pool, q }

// SetLive conecta las señales en vivo de este proceso: salen al guardar y otra vez al terminar el reparto.
func (h *Hub) SetLive(s Sink) { h.live = s }

// Durable dice si lo publicado lo reparte la cola.
func (h *Hub) Durable() bool { return h.queue != nil }

// save guarda el evento y su trabajo. fresh es false si ya existía; nested dice que ctx ya traía una transacción, que es la
// que decide si todo esto queda.
func (h *Hub) save(ctx context.Context, params store.InsertHubEventParams, f Fanout) (row store.Event, fresh, nested bool, err error) {
	_, nested = db.TxFrom(ctx)
	tx, err := db.Begin(ctx, h.pool)
	if err != nil {
		return row, false, nested, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	row, err = store.New(tx).InsertHubEvent(ctx, params)
	if isNoRows(err) {
		return row, false, nested, nil // ya estaba
	} else if err != nil {
		return row, false, nested, err
	}
	f.EventID = row.ID
	if err := h.queue.EnqueueFanout(ctx, tx, f); err != nil {
		return row, false, nested, fmt.Errorf("notify: encolar el reparto: %w", err) // idioma: no (va al registro)
	}
	if err := tx.Commit(ctx); err != nil {
		return row, false, nested, err
	}
	return row, true, nested, nil
}

// RunFanout es el trabajo de la cola: reparte un evento ya guardado. Se puede repetir.
func (h *Hub) RunFanout(ctx context.Context, f Fanout) error {
	row, err := h.q.GetHubEvent(ctx, f.EventID)
	if isNoRows(err) {
		return nil // se borró con su proyecto
	} else if err != nil {
		return err
	}
	ev := Event{Kind: Kind(row.Kind), Actor: row.Actor, Task: row.Task, Subject: row.Subject, Title: row.Title, Body: row.Body,
		Key: row.DedupeKey, Href: f.Href, Targets: f.Targets, Except: f.Except, Coalesce: f.Coalesce, Resolves: f.Resolves, Wordings: f.Wordings}
	if row.Tx != nil {
		ev.Tx = uint64(*row.Tx)
	}
	if err := json.Unmarshal(row.Data, &ev.Data); err != nil {
		return fmt.Errorf("notify: datos ilegibles del evento %d: %w", row.ID, err) // idioma: no (va al registro)
	}
	if row.ProjectID != nil {
		ev.Project, err = h.q.GetProjectByID(ctx, *row.ProjectID)
		if isNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
	}
	err = h.fanout(ctx, ev, row)
	if h.live != nil {
		h.live.Emit(ctx, row)
	}
	return err
}

// fanout cierra lo que el evento da por resuelto, deja los avisos y lo pasa a los webhooks. Un fallo en un paso o en una
// persona no detiene lo demás; el error hace que se repita lo que falta.
func (h *Hub) fanout(ctx context.Context, ev Event, row store.Event) error {
	var failed []error
	if ev.Resolves != "" && ev.Subject != "" && row.ProjectID != nil {
		if err := h.settle(ctx, *row.ProjectID, ev.Resolves, ev.Subject, row.ID); err != nil {
			failed = append(failed, fmt.Errorf("cerrar avisos: %w", err))
		}
	}
	if err := h.deliver(ctx, ev, row); err != nil {
		failed = append(failed, err)
	}
	if ev.Kind == KindRevert {
		if err := h.countReverted(ctx, ev); err != nil {
			failed = append(failed, fmt.Errorf("resúmenes: %w", err)) // idioma: no (va al registro)
		}
	}
	if err := h.toSink(ctx, row); err != nil {
		failed = append(failed, fmt.Errorf("webhooks: %w", err))
	}
	return errors.Join(failed...)
}

func (h *Hub) toSink(ctx context.Context, row store.Event) error {
	if h.sink == nil {
		return nil
	}
	durable, ok := h.sink.(DurableSink)
	if !ok || h.pool == nil {
		// Con su propio plazo: un reparto de avisos lento no le deja al webhook un contexto ya vencido.
		sinkCtx, done := context.WithTimeout(context.WithoutCancel(ctx), fanoutTimeout)
		defer done()
		h.sink.Emit(sinkCtx, row)
		return nil
	}
	return h.atomically(ctx, func(ctx context.Context, q store.Querier) error {
		n, err := q.MarkHubEvent(ctx, store.MarkHubEventParams{EventID: row.ID, Mark: markSink})
		if err != nil || n == 0 {
			return err
		}
		return durable.Record(ctx, row)
	})
}

// atomically corre f en una transacción; el contexto que recibe la lleva, para que nada pida otra conexión. Sin pool (reparto
// en el acto) va sin ella.
func (h *Hub) atomically(ctx context.Context, f func(context.Context, store.Querier) error) error {
	if h.pool == nil {
		return f(ctx, h.q)
	}
	tx, err := db.Begin(ctx, h.pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := f(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// settle cierra los avisos de un asunto anteriores al evento `before` y marca los eventos aún sin repartir para que no los abran.
func (h *Hub) settle(ctx context.Context, project uuid.UUID, kind Kind, subject string, before int64) error {
	if err := h.q.SettleHubEvents(ctx, store.SettleHubEventsParams{ProjectID: project, Kind: string(kind), Subject: subject, Before: before}); err != nil {
		return err
	}
	return h.q.ResolveNotificationsBefore(ctx, store.ResolveNotificationsBeforeParams{ProjectID: project, Kind: string(kind), Subject: subject, Before: before})
}
