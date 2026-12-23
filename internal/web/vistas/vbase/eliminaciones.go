package vbase

import (
	"time"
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

// Note es lo que se dice de una petición abierta.
func (p PendingPurge) Note() string {
	switch {
	case !p.Mine && !p.Alone:
		return "Falta que la confirme otra persona con permiso. Si eliminas, la confirmas."
	case !p.Mine:
		return "No hay nadie más en el proyecto con permiso aparte de quien la pidió."
	case !p.Alone:
		return "La pediste tú: la tiene que confirmar otra persona con permiso."
	case p.restart():
		return "Ahora eres la única persona del proyecto con permiso: vuelve a pedirlo y los 7 días cuentan desde ese momento."
	case p.Ready():
		return "Eres la única persona con permiso y el plazo de 7 días ya pasó."
	}
	return "Eres la única persona con permiso: podrás eliminarlo a partir del " + p.AloneFrom.UTC().Format("2006-01-02 15:04") + " UTC, si quien lo escribió no lo reporta."
}

// purgeSummary es el rótulo de eliminar: de lo ajeno, pedirlo.
func PurgeSummary(second bool, own string) string {
	if second {
		return "Pedir la eliminación"
	}
	return own
}

// confirmLabel es el texto del botón que cumple o repite una petición.
func (p PendingPurge) ConfirmLabel() string {
	if !p.Mine {
		return "Confirmar y eliminar"
	}
	if p.restart() {
		return "Volver a pedir"
	}
	return "Eliminar"
}
