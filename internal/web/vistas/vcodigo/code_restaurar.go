package vcodigo

import (
	"context"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// RestoreVM es la confirmación de una restauración.
type RestoreVM struct {
	vbase.Page
	Action, Path, CancelHref string
	At, Tip                  uint64
	// From es el tronco del que se toma @At cuando no es principal. Lo que se escribe va siempre a principal.
	From string
	// Seen es cómo estaba el archivo en la punta al pintar la página (seenStamp): si al confirmar es otro, no se escribe.
	Seen       string
	Recreates  bool // el archivo no existe en la punta: se vuelve a crear
	Direct     bool // confirmar entra al tronco; si no, crea una propuesta
	Motive     string
	Notes      string
	Alert      string
	Zone       *vbase.ZoneNote
	ZoneUnsure string
	Diff       []vbase.DiffLine
	Added      int
	Removed    int
	Hidden     int
	// NoDiff dice por qué no se enseñan las diferencias (binario o demasiado grande); vacío si hay diff.
	NoDiff string
	// Secret: lo que volvería parece traer una clave; restaurar pide marcar que no la lleva.
	Secret bool
	// Clobber pide confirmar que se reemplaza casi todo lo de ahora; SecretOK conserva la marca de la clave en ese paso.
	Clobber  []jigd.Clobbered
	SecretOK bool
	// SoleApprover pide confirmar antes de proteger una zona donde solo aprueba una persona (zonas_aviso.go).
	SoleApprover bool

	Old, Cur EditSnap `json:"-"`
	Folder   bool     `json:"-"` // la ruta era una carpeta en @At: sigue code_restaurar_carpeta.go
}

func (vm RestoreVM) SaveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.OrgBRestaurarEnTronco.T(ctx)
	}
	return textos.OrgBProponerRestauracion.T(ctx)
}

func (vm RestoreVM) MotiveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.OrgBMotivoCambio.T(ctx)
	}
	return textos.OrgBTituloPropuesta.T(ctx)
}

// Source escribe de dónde sale la versión: `@12`, o `v1@3` si es de otro tronco.
func (vm RestoreVM) Source() string { return escritura.Point(vm.From, vm.At) }

// Elsewhere dice que la versión viene de otro tronco.
func (vm RestoreVM) Elsewhere() bool { return vm.From != "" }

// restoreFromHref abre la restauración en principal de rel como está en trunk@tx.
func restoreFromHref(base, trunk, rel string, tx uint64) string {
	return base + "/restaurar/" + vbase.EscPath(rel) + "?de=" + vbase.RefSeg(trunk, tx)
}

// restoreHref es la dirección que abre la restauración de rel como estaba en @tx.
func RestoreHref(base, rel string, tx uint64) string {
	return base + "/restaurar/" + vbase.EscPath(rel) + "?de=" + strconv.FormatUint(tx, 10)
}
