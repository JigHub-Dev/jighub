package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// diaryEvents apunta lo que el diario trae y jig no conserva siempre: los choques y por qué un @N entró sin `check`. Si el flujo
// llegó seguido desde la última vez, lo que hay que guardar ya vino en sus eventos; si pudo faltar algo, se lee de jig.
func (w *Watcher) diaryEvents(ctx context.Context, p store.Project, st *projState) error {
	if st.tail.gap || st.diary == nil {
		if err := w.uncheckedEvents(ctx, p, st); err != nil {
			return err
		}
		st.tail = diaryTail{}
		return nil
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	for _, ev := range st.tail.events {
		if ev.Seq > *st.diary {
			if err := w.recordDiary(ctx, p, ev); err != nil {
				return err
			}
		}
	}
	if err := w.saveDiaryCursor(ctx, p, st, max(st.tail.seen, *st.diary)); err != nil {
		return err
	}
	st.tail = diaryTail{}
	return nil
}

// recordDiary guarda un suceso del diario, si es de los que se guardan. Repetirlo no lo duplica.
func (w *Watcher) recordDiary(ctx context.Context, p store.Project, ev jigd.Event) error {
	switch {
	case ev.Type == "conflict":
		if err := w.recordClash(ctx, p, ev); err != nil {
			return fmt.Errorf("choque %d: %w", ev.Seq, err)
		}
	case ev.Type == "land_entered" && ev.CheckSkipped != "" && ev.Tx != 0:
		if err := w.Q.RecordCheckSkip(ctx, store.RecordCheckSkipParams{ProjectID: p.ID, Tx: int64(ev.Tx), Reason: ev.CheckSkipped, SeenMs: ev.TimeUnixMs}); err != nil {
			return fmt.Errorf("motivo de @%d sin comprobar: %w", ev.Tx, err) // idioma: no: registro
		}
	}
	return nil
}

// diaryPage es cuántos eventos se piden de una vez: el máximo de jig.
const diaryPage = 1000

// uncheckedEvents lee el diario de jig y guarda por qué entró sin `check` cada cambio nuevo: jig (@234) lo dice en su evento `land_entered`; uno
// anterior no, y no se guarda nada. Lee el diario con un cursor propio que empieza la primera vez que se mira el proyecto y se
// guarda: tras un arranque se sigue desde ahí, así lo que pasó con jighub parado también queda apuntado (si jig aún lo tiene).
//
// De paso guarda los choques (evento `conflict`) para las estadísticas.
func (w *Watcher) uncheckedEvents(ctx context.Context, p store.Project, st *projState) error {
	if st.diary == nil && !st.diarySeeded {
		seq, err := w.Q.DiaryCursor(ctx, p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		st.diarySeeded = true
		if seq > 0 {
			st.diary, st.diarySaved = &seq, seq
		}
	}
	for {
		if st.diary == nil { // desde ahora
			res, err := w.JD.Events(ctx, p.JigdProject, -1, 0)
			if err != nil {
				return err
			}
			return w.saveDiaryCursor(ctx, p, st, res.Cursor)
		}
		res, err := w.JD.EventsAfter(ctx, p.JigdProject, *st.diary, diaryPage)
		if jigd.IsGone(err) {
			st.diary = nil
			continue
		}
		if err != nil {
			return err
		}
		if err := w.still(ctx, p); err != nil {
			return err
		}
		for _, ev := range res.Events {
			if err := w.recordDiary(ctx, p, ev); err != nil {
				return err // el cursor no avanza: se reintenta
			}
		}
		if res.More && res.Cursor <= *st.diary {
			return fmt.Errorf("el diario quedó incompleto: no avanza de página (%d)", res.Cursor) // idioma: no: registro
		}
		if err := w.saveDiaryCursor(ctx, p, st, res.Cursor); err != nil {
			return err
		}
		if !res.More {
			return nil
		}
		if err := jigd.Turn(ctx); err != nil {
			return err
		}
	}
}

// saveDiaryCursor avanza el cursor y, si cambió, lo apunta para seguir desde él tras un arranque.
func (w *Watcher) saveDiaryCursor(ctx context.Context, p store.Project, st *projState, seq int64) error {
	st.diary = &seq
	if seq == st.diarySaved {
		return nil
	}
	if err := w.Q.SaveDiaryCursor(ctx, store.SaveDiaryCursorParams{ProjectID: p.ID, Seq: seq}); err != nil {
		return fmt.Errorf("cursor del diario: %w", err) // idioma: no: registro
	}
	st.diarySaved = seq
	return nil
}

// clashKeep es cuánto se guardan los choques: algo más que el rango más largo de las estadísticas (90 días).
const clashKeep = 100 * 24 * time.Hour

func (w *Watcher) recordClash(ctx context.Context, p store.Project, ev jigd.Event) error {
	var all []string
	if err := json.Unmarshal(ev.Paths, &all); err != nil {
		all = nil // el choque cuenta igual, sin carpetas
	}
	paths := []string{}
	for _, path := range all[:min(len(all), 20)] {
		if len(path) <= 1024 {
			paths = append(paths, path)
		}
	}
	if err := w.Q.RecordLandClash(ctx, store.RecordLandClashParams{ProjectID: p.ID, Seq: ev.Seq, AtMs: ev.TimeUnixMs, Agent: ev.Agent, Paths: paths}); err != nil {
		return err
	}
	return w.Q.TrimLandClashes(ctx, store.TrimLandClashesParams{ProjectID: p.ID, AntesMs: time.Now().Add(-clashKeep).UnixMilli()})
}
