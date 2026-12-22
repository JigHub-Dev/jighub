package live

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// uncheckedEvents guarda por qué entró sin `check` cada cambio nuevo: jig (@234) lo dice en su evento `land_entered`; uno
// anterior no, y no se guarda nada. Lee el diario con un cursor propio que empieza en la primera pasada: lo que entró antes de
// arrancar no queda apuntado.
//
// De paso guarda los choques (evento `conflict`) para las estadísticas, y tras un arranque sigue desde el último que guardó.
func (w *Watcher) uncheckedEvents(ctx context.Context, p store.Project, st *projState) error {
	if st.diary == nil && !st.diarySeeded {
		seq, err := w.Q.LastLandClashSeq(ctx, p.ID)
		if err != nil {
			return err
		}
		st.diarySeeded = true
		if seq > 0 {
			st.diary = &seq
		}
	}
	for range 10 { // lo que quede se lee en la próxima pasada
		after := int64(-1)
		if st.diary != nil {
			after = *st.diary
		}
		res, err := w.JD.Events(ctx, p.JigdProject, after, 0)
		if jigd.IsGone(err) {
			st.diary = nil
			return nil
		}
		if err != nil {
			return err
		}
		if st.diary == nil {
			st.diary = &res.Cursor
			return nil
		}
		if err := w.still(ctx, p); err != nil {
			return err
		}
		for _, ev := range res.Events {
			if ev.Type == "conflict" {
				if err := w.recordClash(ctx, p, ev); err != nil {
					return fmt.Errorf("choque %d: %w", ev.Seq, err) // el cursor no avanza: se reintenta
				}
				continue
			}
			if ev.Type != "land_entered" || ev.CheckSkipped == "" || ev.Tx == 0 {
				continue
			}
			if err := w.Q.RecordCheckSkip(ctx, store.RecordCheckSkipParams{ProjectID: p.ID, Tx: int64(ev.Tx), Reason: ev.CheckSkipped, SeenMs: ev.TimeUnixMs}); err != nil {
				return fmt.Errorf("motivo de @%d sin comprobar: %w", ev.Tx, err) // el cursor no avanza: se reintenta
			}
		}
		st.diary = &res.Cursor
		if !res.More {
			break
		}
	}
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
