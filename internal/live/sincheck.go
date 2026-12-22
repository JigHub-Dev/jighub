package live

import (
	"context"
	"fmt"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// uncheckedEvents guarda por qué entró sin `check` cada cambio nuevo: jig (@234) lo dice en su evento `land_entered`; uno
// anterior no, y no se guarda nada. Lee el diario con un cursor propio que empieza en la primera pasada: lo que entró antes de
// arrancar no queda apuntado.
func (w *Watcher) uncheckedEvents(ctx context.Context, p store.Project, st *projState) error {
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
