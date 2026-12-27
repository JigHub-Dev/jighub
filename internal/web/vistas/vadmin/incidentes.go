package vadmin

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// IncidentRow es una fila de la lista: un incidente abierto o cerrado.
type IncidentRow struct {
	ID        int64
	Open      bool
	Reason    string
	Opened    time.Time
	Closed    time.Time // cero si sigue abierto o si jig no guardó la hora del cierre
	Ms        int64     // tiempo roto en ms; -1 si jig no guardó cuándo se cerró
	Length    string
	ClosedBy  uint64 // @N que lo cerró
	Dismissed *jigd.Dismissal
	Culprit   *jigd.Responsible
	Revert    *jigd.Revert
	Data      jigd.Incident `json:"-"` // lo que jig sabe del incidente, abierto o cerrado
	Owner     string
	Notes     int
	Href      string
}

// IncidentSummary es el resumen de arriba de la lista.
type IncidentSummary struct {
	Total, Open, Closed, Reverted int
	MTTR                          string // tiempo medio de recuperación entre los cerrados con hora; "" si no hay
	Longest                       string
	NoClose                       int // cerrados sin hora de cierre: no cuentan en el tiempo medio
}

// IncidentsVM es el dato de la lista de incidentes.
type IncidentsVM struct {
	vbase.Page
	Enabled   bool
	Anonymous bool
	// NotesHidden: quien mira no es miembro del proyecto ni de su organización (con o sin sesión): las notas de postmortem son de los miembros.
	NotesHidden bool
	Rows        []IncidentRow
	Sum         IncidentSummary
	Hidden      int // incidentes que jig cuenta en sus estadísticas pero ya no guarda en la historia
	Weeks       []IncidentWeek
	// AutoOn: los incidentes van solos a la cola al abrirse; CanAuto: quien mira puede encenderlo o apagarlo.
	AutoOn  bool
	CanAuto bool
}

// TimelineEvt es un hito de la línea de tiempo.
type TimelineEvt struct {
	Icon   string
	Tone   string // peligro | ok | aviso | info | neutro
	At     time.Time
	NoTime bool // jig no da la hora de este hito: se coloca por orden
	Title  string
	Detail string
	Links  []TimelineLink
	Key    int64 `json:"-"`
}

// TimelineLink es un enlace a un cambio dentro de un hito.
type TimelineLink struct {
	Label string
	Href  string
}

// NoteVM es una nota de postmortem ya renderizada.
type NoteVM struct {
	ID     int64
	Author string // nombre visible; «persona eliminada» si la cuenta ya no existe
	Handle string
	At     time.Time
	HTML   string
	Mine   bool // la escribió quien mira: puede borrarla

	AuthorID uuid.UUID `json:"-"`
}

// IncidentPageVM es el dato de la página de un incidente.
type IncidentPageVM struct {
	vbase.Page
	Row      IncidentRow
	Gone     bool   // jig ya no guarda el incidente (solo quedan las notas de jighub)
	Summary  string // salida del verificador, solo del abierto
	Suspects []vbase.Suspect
	Culprit  *vbase.Suspect
	UndoHref string // revertir al culpable; "" si quien mira no puede o ya está deshecho
	// UndoneBy es el @N que ya deshizo al culpable con el incidente aún abierto; 0 si sigue en pie.
	UndoneBy uint64
	// SuspectUndo es, sin culpable señalado, la reversión de cada sospechoso que quien mira puede deshacer.
	SuspectUndo map[uint64]string
	Failures    []jigd.TestFailure
	FailuresOf  uint64 // @N cuyos fallos se listan
	FailedTests []string
	Revert      *vbase.RevertVM
	FixTx       uint64
	Timeline    []TimelineEvt
	Gaps        []string
	OwnerName   string
	Claimed     bool
	CanClaim    bool
	CanRelease  bool
	Stale       bool // quien lo tiene lleva el plazo sin señales y se puede relevar
	OwnerUnread bool // no se pudo leer quién lo lleva
	Anonymous   bool
	NotesHidden bool // no es miembro: ve el incidente, no las notas
	CanWrite    bool
	Notes       []NoteVM
	NotesFailed bool // no se pudieron leer: no es que no haya
	NotePage    int  // página de notas que se ve, desde 1
	NotePages   int
	Draft       string
	DraftErr    string
	Base        string
	// Issue es el issue con el que se mandó a la cola (0: no se mandó); CanQueue, que quien mira puede mandarlo ahora.
	Issue    int
	CanQueue bool
}

// notePageHref es la dirección de una página de notas.
func NotePageHref(base string, page int) string {
	if page <= 1 {
		return base
	}
	return base + "?notas=" + strconv.Itoa(page)
}

// horaAbs y isoUTC pintan la hora de un hito: la línea de tiempo enseña la hora exacta y deja la relativa en el título.
func horaAbs(ctx context.Context, t time.Time) string { return idioma.DiaHora(ctx, t.Local()) }

func isoUTC(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func rotoTxt(ctx context.Context, r IncidentRow) string {
	switch {
	case r.Open:
		return textos.OrgDIncBrokenFor.T(ctx, IncidentDur(ctx, r.Length))
	case r.Dismissed != nil:
		return textos.OrgDIncDismissedBy.T(ctx, r.Dismissed.Agent, r.Dismissed.Reason)
	case r.Ms >= 0:
		return textos.OrgDIncWasBroken.T(ctx, IncidentDur(ctx, r.Length))
	}
	return textos.OrgDIncUnknownClose.T(ctx)
}

func notesLabel(ctx context.Context, n int) string {
	if n == 0 {
		return textos.OrgDIncNoNotes.T(ctx)
	}
	return textos.OrgDIncNNotes.T(ctx, n)
}

// IncidentDur pasa al idioma de ctx la duración de un incidente (la de vbase.FmtDur o «sin dato»).
func IncidentDur(ctx context.Context, s string) string {
	if s == textos.OrgDNoData.En(idioma.ES) {
		return textos.OrgDNoData.T(ctx)
	}
	return DurIn(ctx, s)
}

// IncidentReason es r.Reason (enclaro.RazonDeIncidente) en el idioma de ctx.
func IncidentReason(ctx context.Context, r IncidentRow) string {
	if idioma.Actual(ctx) == idioma.ES {
		return r.Reason
	}
	t := textos.OrgDReasonUnknown
	switch r.Data.Reason {
	case "multiple_culprits":
		t = textos.OrgDReasonMultiple
	case "interaction":
		t = textos.OrgDReasonInteraction
	case "no_baseline":
		t = textos.OrgDReasonNoBaseline
	case "search_exhausted":
		t = textos.OrgDReasonExhausted
	case "revert_not_clean":
		t = textos.OrgDReasonNotClean
	case "culprit_not_revertible":
		t = textos.OrgDReasonNoRevert
	case "unstable_failure":
		t = textos.OrgDReasonUnstable
	case "tip_moving":
		t = textos.OrgDReasonTipMoving
	case "auto_revert_off":
		t = textos.OrgDReasonRevertOff
	case "frozen":
		t = textos.OrgDReasonFrozen
	case "tests_failed", "failed":
		t = textos.OrgDReasonFailed
	}
	return t.T(ctx)
}
