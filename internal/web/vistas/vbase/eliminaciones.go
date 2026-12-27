package vbase

import (
	"context"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// PendingPurge es una petición abierta, para quien mira.
type PendingPurge struct {
	By   string
	At   time.Time
	Mine bool // la pidió quien mira: no la confirma él
	// Alone: nadie más del proyecto puede confirmarla. AloneFrom es desde cuándo la cumple entonces quien la pidió; cero con
	// Alone: la espera no ha empezado (tiene que volver a pedirlo).
	Alone     bool
	AloneFrom time.Time
}

// restart: quien mira la pidió con más gente y ahora está sola; repetirlo empieza la espera.
func (p PendingPurge) restart() bool { return p.Mine && p.Alone && p.AloneFrom.IsZero() }

// Ready dice si quien mira, moderando y sin haber escrito el texto, ya puede cumplirla.
func (p PendingPurge) Ready() bool {
	return !p.Mine || p.restart() || p.Alone && !time.Now().Before(p.AloneFrom)
}

// Note es lo que se dice de una petición abierta, en español.
func (p PendingPurge) Note() string {
	return p.NoteIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// NoteIn es Note en el idioma de ctx.
func (p PendingPurge) NoteIn(ctx context.Context) string {
	switch {
	case !p.Mine && !p.Alone:
		return textos.OrgCElimFaltaConfirmar.T(ctx)
	case !p.Mine:
		return textos.OrgCElimNadieMas.T(ctx)
	case !p.Alone:
		return textos.OrgCElimLaPedisteTu.T(ctx)
	case p.restart():
		return textos.OrgCElimAhoraSolo.T(ctx)
	case p.Ready():
		return textos.OrgCElimPlazoPasado.T(ctx)
	}
	return textos.OrgCElimPodrasDesde.T(ctx, p.AloneFrom.UTC().Format("2006-01-02 15:04"))
}

// purgeSummary es el rótulo de eliminar: de lo ajeno, pedirlo.
func PurgeSummary(second bool, own string) string {
	return PurgeSummaryIn(idioma.Con(context.Background(), string(idioma.ES)), second, own)
}

// PurgeSummaryIn es PurgeSummary en el idioma de ctx; own llega ya traducido.
func PurgeSummaryIn(ctx context.Context, second bool, own string) string {
	if second {
		return textos.OrgCElimPedir.T(ctx)
	}
	return own
}

// confirmLabel es el texto del botón que cumple o repite una petición, en español.
func (p PendingPurge) ConfirmLabel() string {
	return p.ConfirmLabelIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// ConfirmLabelIn es ConfirmLabel en el idioma de ctx.
func (p PendingPurge) ConfirmLabelIn(ctx context.Context) string {
	if !p.Mine {
		return textos.OrgCElimConfirmar.T(ctx)
	}
	if p.restart() {
		return textos.OrgCElimVolverAPedir.T(ctx)
	}
	return textos.ComunEliminar.T(ctx)
}
