package live

// La historia que alguien sube desde su máquina con `jig git upload` entra como un @N por confirmación, miles de golpe. El índice
// la guarda como `import` (jigd.Record.Uploaded), así que no sale aviso, webhook ni `fixes` por cada una; aquí se cuenta una sola
// vez por subida, cuando deja de crecer (docs/WEBHOOKS.md, «Historia subida desde git»).

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	// historyQuiet es cuánto lleva sin crecer una subida para darla por terminada y anunciarla.
	historyQuiet = time.Minute
	// historyPause separa dos subidas: jig entra cada una seguida, confirmación tras confirmación.
	historyPause = 30 * time.Minute
	// historyFresh: una subida más vieja, vista por primera vez, ya no es una novedad.
	historyFresh = 24 * time.Hour
	historyPage  = 500
)

// broughtRow dice si la fila del índice es historia subida: el @1 de una importación de jig también es `import` y no lo es.
func broughtRow(r store.TrunkIndex) bool { return r.Kind == "import" && r.Tx > 1 }

// broughtAt es cuándo llegó aquí una fila traída: lo subido con jig lleva en LandedAt la fecha del origen, no la de llegada.
func broughtAt(r store.TrunkIndex) time.Time {
	if r.DeclaredAt.Valid {
		return r.DeclaredAt.Time
	}
	return r.LandedAt.Time
}

// historyEvent publica el aviso de la subida pendiente. Si falla, sigue pendiente; la Key evita repetirlo.
func (w *Watcher) historyEvent(ctx context.Context, p store.Project, st *projState) error {
	quiet := w.HistoryQuiet
	if quiet == 0 {
		quiet = historyQuiet
	}
	st.historyAt = time.Time{}
	if st.brought == 0 {
		return nil
	}
	if left := quiet - time.Since(st.broughtSeen); left > 0 {
		st.historyAt = time.Now().Add(left)
		return nil
	}
	from, at, declared, err := w.historyBlock(ctx, p.ID, st.brought)
	if err != nil {
		return fmt.Errorf("historia subida: %w", err)
	}
	if from != 0 && time.Since(at) < historyFresh {
		entered := "@" + strconv.FormatUint(from, 10)
		if from != st.brought {
			entered = "de " + entered + " a @" + strconv.FormatUint(st.brought, 10)
		}
		title := "Se subió historia de git a " // idioma: no (aviso guardado)
		if declared {
			title = "Se subió historia a " // idioma: no (aviso guardado)
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindHistory, Tx: st.brought,
			Title: title + w.fullName(p),
			Body:  "Entró " + entered + ". Es historia traída: no cierra issues, no avisa a quien menciona y no suma actividad a nadie.", // idioma: no (aviso guardado)
			Href:  w.base(p), Data: map[string]any{"from": from, "to": st.brought},
			Key: fmt.Sprintf("historia:%s:%d", p.ID, from),
		}); err != nil {
			return fmt.Errorf("aviso de historia subida: %w", err) // idioma: no (error interno)
		}
	}
	st.brought = 0
	return nil
}

// historyBlock es el primer @N de la subida que llega hasta `to` (0 si `to` no es historia subida), cuándo entró `to` y si se
// subió con jig.
func (w *Watcher) historyBlock(ctx context.Context, project uuid.UUID, to uint64) (from uint64, at time.Time, declared bool, err error) {
	var next time.Time
	for tx := int64(to); ; {
		rows, err := w.Q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: project, Tx: tx, Limit: historyPage})
		if err != nil {
			return 0, at, false, err
		}
		for _, r := range rows {
			if !broughtRow(r) || from != 0 && next.Sub(broughtAt(r)) > historyPause {
				return from, at, declared, nil
			}
			if from == 0 {
				at, declared = broughtAt(r), r.DeclaredAt.Valid
			}
			from, next = uint64(r.Tx), broughtAt(r)
		}
		if len(rows) < historyPage {
			return from, at, declared, nil
		}
		tx = rows[len(rows)-1].Tx - 1
	}
}
