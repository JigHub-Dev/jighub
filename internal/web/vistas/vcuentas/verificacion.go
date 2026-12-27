package vcuentas

import (
	"context"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/incidentes"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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
	// OwnerUnread: no se pudo leer quién lo lleva.
	OwnerUnread bool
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
func (h RetenidoVM) Why(ctx context.Context) string {
	if h.Back != "" {
		return textos.CuentasEmpresaVerifVuelto.T(ctx, h.backIn(ctx))
	}
	switch {
	case h.Says(jigd.SaidConfigOnly):
		return textos.CuentasEmpresaVerifSoloReglas.T(ctx)
	case h.Says(jigd.SaidNotConfirmed):
		return textos.CuentasEmpresaVerifNoConfirma.T(ctx)
	}
	why := textos.CuentasEmpresaVerifUnSoloRunner.T(ctx)
	if h.Says(jigd.SaidSameResponsible) {
		return why + " " + textos.CuentasEmpresaVerifMismoDueno.T(ctx)
	}
	return why + " " + textos.CuentasEmpresaVerifSiMismoDueno.T(ctx)
}

// backIn es Back en el idioma de ctx: en español, tal cual llegó; en otro, rehecho con lo que dice jig.
func (h RetenidoVM) backIn(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES || h.RevertedBy == 0 {
		return h.Back
	}
	out := textos.CuentasEmpresaVerifVolvio.T(ctx, h.RevertedBy, h.BackBy)
	if len(h.BackPaths) == 0 {
		return out
	}
	paths := make([]string, len(h.BackPaths))
	for i, p := range h.BackPaths {
		paths[i], _ = issues.VisibleLine(p)
	}
	return out + " (" + strings.Join(paths, ", ") + ")"
}

// State dice cómo está el verde respecto al cambio.
func (h RetenidoVM) State(ctx context.Context) string {
	switch {
	case h.StillRed:
		return textos.CuentasEmpresaVerifSigueRojo.T(ctx, h.Tx)
	case h.Green != nil:
		return textos.CuentasEmpresaVerifYaPasan.T(ctx, *h.Green)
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
	// Superseded: falló, pero @verde ya cubre su punta.
	Superseded bool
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
	// RunsUnread: no se pudieron leer las corridas.
	RunsUnread bool
	Past       []PastIncident
	Tests      []vbase.TestRow
	BrokenTot  string
	Quality    string // «6 de 7 corridas en verde»
	RunsKept   int
	RunsOlder  string // enlace a las corridas anteriores
}

// reasonLabel dice en una frase por qué jig abrió el incidente.
func ReasonLabel(r string) string { return incidentes.Razon(r) }

// ReasonLabelIn es ReasonLabel en el idioma de ctx.
func ReasonLabelIn(ctx context.Context, r string) string {
	switch r {
	case "multiple_culprits":
		return textos.CuentasEmpresaVerifRazonVarios.T(ctx)
	case "interaction":
		return textos.CuentasEmpresaVerifRazonJuntos.T(ctx)
	case "no_baseline":
		return textos.CuentasEmpresaVerifRazonSinVerde.T(ctx)
	case "search_exhausted":
		return textos.CuentasEmpresaVerifRazonAgotada.T(ctx)
	case "revert_not_clean":
		return textos.CuentasEmpresaVerifRazonChoca.T(ctx)
	case "culprit_not_revertible":
		return textos.CuentasEmpresaVerifRazonNoRevierte.T(ctx)
	case "unstable_failure":
		return textos.CuentasEmpresaVerifRazonInestable.T(ctx)
	case "tip_moving":
		return textos.CuentasEmpresaVerifRazonTroncoMueve.T(ctx)
	case "auto_revert_off":
		return textos.CuentasEmpresaVerifRazonApagada.T(ctx)
	case "frozen":
		return textos.CuentasEmpresaVerifRazonCongelado.T(ctx)
	case "tests_failed", "failed":
		return textos.CuentasEmpresaVerifRazonFallaron.T(ctx)
	}
	return textos.CuentasEmpresaVerifRazonSinSenal.T(ctx)
}

const (
	failsShown    = 5
	suspectsShown = 3
)

// Explain cuenta qué pasó: un incidente es justo el caso en que el servidor no puede arreglarlo solo.
func (in IncidentVM) Explain() string {
	return in.ExplainIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// ExplainIn es Explain en el idioma de ctx.
func (in IncidentVM) ExplainIn(ctx context.Context) string {
	why := ReasonLabelIn(ctx, in.Reason)
	return textos.CuentasEmpresaVerifExplica.T(ctx, strings.ToUpper(why[:1])+why[1:])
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
	return vm.NextRunIn(idioma.Con(context.Background(), string(idioma.ES)), folders)
}

// NextRunIn es NextRun en el idioma de ctx.
func (vm VerifyVM) NextRunIn(ctx context.Context, folders bool) string {
	switch {
	case vm.Running:
		return textos.CuentasEmpresaVerifEnMarcha.T(ctx)
	case vm.Mode == "manual" && folders:
		return textos.CuentasEmpresaVerifManualCarpetas.T(ctx)
	case vm.Mode == "manual":
		return textos.CuentasEmpresaVerifManual.T(ctx)
	}
	return textos.CuentasEmpresaVerifSola.T(ctx)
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

// scopeText es vbase.ScopeTxt en el idioma de ctx.
func scopeText(ctx context.Context, s string) string {
	switch s {
	case "full":
		return textos.CuentasDatosAlcanceCompleta.T(ctx)
	case "affected":
		return textos.CuentasDatosAlcanceAfectado.T(ctx)
	case "narrow":
		return textos.CuentasDatosAlcanceEstrecha.T(ctx)
	case "receipt":
		return textos.CuentasDatosAlcanceComprobante.T(ctx)
	case "unchanged":
		return textos.CuentasDatosAlcanceSinCambios.T(ctx)
	}
	return s
}

// hookURLHint es vbase.HookURLHint en el idioma de ctx.
func hookURLHint(ctx context.Context, private bool) string {
	if private {
		return textos.CuentasDatosGanchoPrivadas.T(ctx)
	}
	return textos.CuentasDatosGanchoPublica.T(ctx)
}
