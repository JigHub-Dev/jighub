package live

// Lo que entra en un tronco que no es principal: en los de versión, para avisarlo fuera (OnVersionLand); en cualquiera, si está
// congelado. El principal se sigue por sus eventos (landEvents); de los demás jighub no guarda índice, así que se leen de jig
// desde lo último avisado (troncos_vistos.go).

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// otherTrunkPage es cuántos cambios de un tronco se piden de una vez.
const otherTrunkPage = 100

func (w *Watcher) otherTrunkLands(ctx context.Context, p store.Project, st *projState, trunks []jigd.TrunkInfo) error {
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
	s, err := w.seenOf(ctx, p, st)
	if err != nil {
		return err
	}
	for _, t := range trunks {
		mark := s.Trunks[t.Name]
		if mark.Tx > t.Tip {
			mark.Tx = 0 // otro tronco con el mismo nombre
		}
		seen := mark.Tx
		if t.Origin != nil && seen < 1 {
			seen = 1 // cada tronco numera lo suyo, y su @1 es el nacimiento
		}
		version := w.OnVersionLand != nil && !strings.HasPrefix(t.Name, "propuesta/")
		if t.Name == jigd.Principal || t.IsClosed() || t.Tip <= seen || !frozen && !version {
			continue
		}
		from := strconv.FormatInt(s.AtMs, 10)
		if mark.Tx > 0 {
			from = "@" + strconv.FormatUint(mark.Tx, 10)
		}
		lands, err := w.landsAfter(jigd.WithTrunk(ctx, t.Name), p.JigdProject, from, seen)
		if err != nil {
			return err
		}
		if err := w.still(ctx, p); err != nil {
			return err
		}
		mark.Tx = t.Tip
		for _, r := range lands {
			mark.Tx = max(mark.Tx, r.Tx)
			if frozen && !r.Time().Before(since) {
				w.OnOtherTrunkLand(ctx, p, t.Name, r.Tx, r.Agent, r.Time())
			}
			if version {
				w.OnVersionLand(ctx, p, t.Name, r)
			}
		}
		s.mark(t.Name, mark)
	}
	return nil
}

// landsAfter son los lands del tronco de ctx posteriores a seen, del más viejo al más nuevo, en las páginas que hagan falta.
func (w *Watcher) landsAfter(ctx context.Context, project, since string, seen uint64) ([]jigd.Record, error) {
	var out []jigd.Record
	q := jigd.LogQuery{Since: since, Limit: otherTrunkPage}
	for {
		page, err := w.JD.LogQuery(ctx, project, q)
		if err != nil {
			return nil, err
		}
		for _, r := range page.Records {
			if r.Tx > seen && r.IndexKind() == "land" {
				out = append(out, r)
			}
		}
		next := page.NextBefore
		if !page.More || next == nil || *next <= seen+1 {
			break
		}
		// Dar lo leído por entero perdería lands: con error, lo ya visto no se mueve y se reintenta.
		if q.Before > 0 && *next >= q.Before {
			return nil, fmt.Errorf("la historia del tronco quedó incompleta: no avanza de página (@%d)", *next) // idioma: no (registro)
		}
		q.Before = *next
		if err := jigd.Turn(ctx); err != nil {
			return nil, err
		}
	}
	slices.Reverse(out)
	return out, nil
}
