package vcodigo

import (
	"context"
	"jighub/internal/escritura"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// RestoreFolderVM es la confirmación de la restauración de una carpeta.
type RestoreFolderVM struct {
	vbase.Page
	Action, Path, CancelHref string
	At, Tip                  uint64
	From                     string // tronco del que se toma @At; "" es principal
	Direct                   bool   // confirmar entra al tronco; si no, crea una propuesta
	Motive, Notes, Alert     string
	Zone                     *vbase.ZoneNote
	ZoneUnsure               string
	Files                    []RestoreFolderFile
	Problems                 []escritura.Problem
	Secrets                  []string // parecen guardar secretos: hay que confirmarlo
	MaxFiles                 int
	MaxBytes                 int64
	Blocked                  bool // no se puede restaurar entera: no hay formulario
	// Clobber son las rutas donde hay que confirmar que se reemplaza casi todo lo de ahora.
	Clobber []string
}

// RestoreFolderFile es lo que le pasa a un archivo. Diff va vacío si no se enseña (Note dice por qué).
type RestoreFolderFile struct {
	Path, Verb, Moved, Note string
	Diff                    []vbase.DiffLine
	Added, Removed, Hidden  int
}

func (vm RestoreFolderVM) SaveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.OrgBRestaurarEnTronco.T(ctx)
	}
	return textos.OrgBProponerRestauracion.T(ctx)
}

func (vm RestoreFolderVM) MotiveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.OrgBMotivoCambio.T(ctx)
	}
	return textos.OrgBTituloPropuesta.T(ctx)
}

// Source escribe de dónde sale la carpeta: `@12`, o `v1@3` si es de otro tronco.
func (vm RestoreFolderVM) Source() string { return escritura.Point(vm.From, vm.At) }
