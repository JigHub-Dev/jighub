package live

// Lo que entra en un tronco que no es principal: en los de versión, para avisarlo fuera (OnVersionLand); en cualquiera, si está
// congelado. El principal se sigue por sus eventos (landEvents); de los demás jighub no guarda índice, así que se leen de jig.
// No se repasa lo anterior a este proceso: tras un reinicio no vuelve a avisar de lo ya avisado.

import (
	"context"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// otherTrunkPage es cuántos cambios de un tronco se miran por pasada.
const otherTrunkPage = 100

func (w *Watcher) otherTrunkLands(ctx context.Context, p store.Project, st *projState) error {
	if st.otherBorn.IsZero() {
		st.otherBorn = time.Now()
	}
	var since time.Time
	frozen := false
	if w.OtherTrunksFrozen != nil && w.OnOtherTrunkLand != nil {
		var err error
		if since, frozen, err = w.OtherTrunksFrozen(ctx, p.ID); err != nil {
			return err
		}
	}
	if !frozen && w.OnVersionLand == nil {
		return nil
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
		if t.Origin != nil && seen < 1 {
			seen = 1 // cada tronco numera lo suyo, y su @1 es el nacimiento
		}
		version := w.OnVersionLand != nil && !strings.HasPrefix(t.Name, "propuesta/")
		if t.Name == jigd.Principal || t.IsClosed() || t.Tip <= seen || !frozen && !version {
			continue
		}
		page, err := w.JD.LogQuery(jigd.WithTrunk(ctx, t.Name), p.JigdProject, jigd.LogQuery{Since: strconv.FormatInt(st.otherBorn.UnixMilli(), 10), Limit: otherTrunkPage})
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
			if frozen && !r.Time().Before(since) {
				w.OnOtherTrunkLand(ctx, p, t.Name, r.Tx, r.Agent, r.Time())
			}
			if version {
				w.OnVersionLand(ctx, p, t.Name, r)
			}
		}
		st.otherSeen[t.Name] = t.Tip
	}
	return nil
}
