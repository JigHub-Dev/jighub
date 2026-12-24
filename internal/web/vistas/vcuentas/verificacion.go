package vcuentas

import (
	"fmt"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// IncidentVM es el incidente abierto.
type IncidentVM struct {
	jigd.Incident
	Opened    time.Time
	Broken    string // tiempo roto hasta ahora
	Suspects  []vbase.Suspect
	Culprit   *vbase.Suspect
	Fails     []jigd.TestFailure // pruebas rotas, con archivo y línea si el proyecto los configura
	OwnerName string
	CanClaim  bool
	Claimed   bool
	// Stale: quien lo tiene lleva el plazo sin señales y se puede relevar.
	Stale bool
}

// RetenidoVM es un cambio retenido (jigd.Held): sospechoso sin confirmar, que el servidor no revierte.
type RetenidoVM struct {
	jigd.Held
	At         time.Time
	Motive     string
	CanAct     bool
	RevertHref string // vacío si aquí no se puede revertir desde la web
	Back       string // ya revertido y vuelto en parte (enclaro.Volvio); vacío si sigue sin revertir
}

// Why dice por qué quedó retenido, según lo que dijo jig.
func (h RetenidoVM) Why() string {
	if h.Back != "" {
		return "Este cambio " + h.Back + "."
	}
	said := strings.Join(h.Said, "\n")
	switch {
	case strings.Contains(said, "solo cambia jig.toml"):
		return "Solo cambia las reglas del proyecto (jig.toml), y eso el servidor no lo deshace por su cuenta."
	case strings.Contains(said, "no lo confirma"):
		return "Una segunda ejecución de las pruebas no le dio la razón a la primera, así que el servidor no revierte."
	}
	why := "Solo un runner ha dicho que este cambio rompe las pruebas y ningún otro lo ha confirmado, así que el servidor no revierte. Para que revierta solo hace falta un segundo runner con otra clave."
	if strings.Contains(said, "comparten responsable") {
		return why + " Los que hay son del mismo responsable y cuentan como uno, salvo que la instalación lleve trust_own_org_runners."
	}
	return why + " Si los dos son del mismo responsable, la instalación tiene que llevar además trust_own_org_runners."
}

// State dice cómo está el verde respecto al cambio.
func (h RetenidoVM) State() string {
	switch {
	case h.StillRed:
		return fmt.Sprintf("El verde no avanza más allá mientras las pruebas sigan en rojo por @%d, y una rotura nueva quedaría tapada.", h.Tx)
	case h.Green != nil:
		return fmt.Sprintf("Las pruebas ya pasan en @%d, pero nadie ha cerrado la sospecha.", *h.Green)
	}
	return ""
}

// RunVM es una corrida del verificador.
type RunVM struct {
	ID       uint64
	At       time.Time
	OK       bool
	Scope    string
	Tip      uint64
	Duration string
	From, To uint64 // cambios que cubrió (los posteriores a la última corrida que pasó, hasta la suya)
	Fail     int
	Flaky    int
}

// PastIncident es un incidente cerrado.
type PastIncident struct {
	ID       int64
	Reason   string
	Opened   time.Time
	Length   string
	ClosedBy uint64
}

// VerifyVM es el dato de la pantalla Verificación.
type VerifyVM struct {
	vbase.Page
	Verify    jigd.VerifyFull
	Mode      string
	Running   bool
	CanCancel bool
	Cancel    *CancelNote
	Outcome   string // ?corrida= tras cancelar: "cancelada" o "nada"
	RunSince  time.Time
	LastRun   *RunVM
	GreenAge  time.Time
	Incident  *IncidentVM
	Held      []RetenidoVM
	Reverts   []vbase.RevertVM
	Runs      []RunVM
	Past      []PastIncident
	Tests     []vbase.TestRow
	BrokenTot string
	Quality   string // «6 de 7 corridas en verde»
	RunsKept  int
	RunsOlder string // enlace a las corridas anteriores
}

// reasonLabel dice en una frase por qué jig abrió el incidente.
func ReasonLabel(r string) string { return incidentes.Razon(r) }

const (
	failsShown    = 5
	suspectsShown = 3
)

// Explain cuenta qué pasó: un incidente es justo el caso en que el servidor no puede arreglarlo solo.
func (in IncidentVM) Explain() string {
	why := ReasonLabel(in.Reason)
	return strings.ToUpper(why[:1]) + why[1:] + ", así que el servidor no revierte nada por su cuenta. El incidente se cierra con la primera corrida en verde."
}

// ShowSummary: el resumen de jig suele ser «prueba y 19 más», que la lista ya cuenta; se enseña cuando dice algo más.
func (in IncidentVM) ShowSummary() bool {
	for _, f := range in.Fails {
		if strings.HasPrefix(in.Summary, f.Test+" y ") || in.Summary == f.Test {
			return false
		}
	}
	return in.Summary != ""
}

// NextRun dice si alguien va a volver a probar: en modo manual, sin nadie que lo pida, el incidente no se cierra.
func (vm VerifyVM) NextRun(folders bool) string {
	switch {
	case vm.Running:
		return "Ahora hay una corrida en marcha: si sale en verde, se cierra solo."
	case vm.Mode == "manual" && folders:
		return "El verificador está en modo manual y no hay ninguna corrida en marcha: alguien tiene que pedirla con «jig verify --now»."
	case vm.Mode == "manual":
		return "El verificador está en modo manual y no hay ninguna corrida en marcha: alguien tiene que pedirla."
	}
	return "El servidor vuelve a probar por su cuenta."
}

// failures junta las pruebas que jig da por rotas con el archivo y la línea que la cobertura conozca.
func Failures(tests []string, seen []jigd.TestFailure) []jigd.TestFailure {
	if len(tests) == 0 {
		return seen
	}
	out := make([]jigd.TestFailure, 0, len(tests))
	for _, t := range tests {
		f := jigd.TestFailure{Test: t}
		for _, s := range seen {
			if s.Test == t || strings.HasSuffix(t, "::"+s.Test) {
				f.File, f.Line, f.Flaky = s.File, s.Line, s.Flaky
				break
			}
		}
		out = append(out, f)
	}
	return out
}
