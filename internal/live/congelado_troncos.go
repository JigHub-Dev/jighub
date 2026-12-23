package live

// Lo que entra en un tronco que no es principal mientras está congelado. El principal se sigue por sus eventos (landEvents); de
// los demás jighub no guarda índice, así que solo se leen mientras rige una congelación que los alcanza. No se repasa lo
// anterior a este proceso: tras un reinicio no vuelve a avisar de lo ya avisado.

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// otherTrunkPage es cuántos cambios de un tronco se miran por pasada.
const otherTrunkPage = 100

func (w *Watcher) otherTrunkLands(ctx context.Context, p store.Project, st *projState) error {
	if w.OtherTrunksFrozen == nil || w.OnOtherTrunkLand == nil {
		return nil
	}
	if st.otherBorn.IsZero() {
		st.otherBorn = time.Now()
	}
	since, frozen, err := w.OtherTrunksFrozen(ctx, p.ID)
	if err != nil || !frozen {
		return err
	}
	if since.Before(st.otherBorn) {
		since = st.otherBorn
	}
	trunks, err := w.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if st.otherSeen == nil {
		st.otherSeen = map[string]uint64{}
	}
	for _, t := range trunks.Trunks {
		seen := st.otherSeen[t.Name]
		if t.Origin != nil && t.Origin.Tx > seen {
			seen = t.Origin.Tx // hasta ahí es historia del tronco del que salió
		}
		if t.Name == jigd.Principal || t.IsClosed() || t.Tip <= seen {
			continue
		}
		page, err := w.JD.LogQuery(jigd.WithTrunk(ctx, t.Name), p.JigdProject, jigd.LogQuery{Since: strconv.FormatInt(since.UnixMilli(), 10), Limit: otherTrunkPage})
		if err != nil {
			return err
		}
		if err := w.still(ctx, p); err != nil {
			return err
		}
		for i := len(page.Records) - 1; i >= 0; i-- { // del más viejo al más nuevo
			r := page.Records[i]
			if r.Tx <= seen || r.IndexKind() != "land" {
				continue
			}
			w.OnOtherTrunkLand(ctx, p, t.Name, r.Tx, r.Agent, r.Time())
		}
		st.otherSeen[t.Name] = t.Tip
	}
	return nil
}
