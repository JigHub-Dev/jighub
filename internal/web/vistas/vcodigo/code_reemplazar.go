package vcodigo

import (
	"context"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/reemplazo"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// ReplaceForm es lo que se escribió en el formulario.
type ReplaceForm struct {
	Find, With, Paths, Exclude string
	Mode                       string // "", "wildcard" o "regex"
	IgnoreCase, Word           bool
}

func (f ReplaceForm) Options() reemplazo.Options {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	return reemplazo.Options{Find: f.Find, With: f.With, Mode: f.Mode, IgnoreCase: f.IgnoreCase, Word: f.Word, Paths: split(f.Paths), Exclude: split(f.Exclude)}
}

// RegexOn dice si la instalación admite expresiones regulares: sin ellas no se ofrecen.
func (ReplaceForm) RegexOn() bool { return codesearch.RegexOn() }

// ReplaceFile es un archivo de la vista previa.
type ReplaceFile struct {
	Path, Secret    string
	Matches, Hidden int
	Added, Removed  int
	Diff            []vbase.DiffLine
	Omitted         bool
	Chosen          bool
}

// ReplaceVM es la página: el formulario y, si se buscó algo, la vista previa.
type ReplaceVM struct {
	vbase.Page
	Action     string
	Form       ReplaceForm
	Previewed  bool
	Tx         uint64
	Direct     bool // confirmar entra al tronco; si no, crea una propuesta
	Files      []ReplaceFile
	Matches    int
	Binary     int
	Skipped    []reemplazo.Skip
	More       int
	Incomplete string
	Motive     string
	Notes      string
	Alert      string
	Problems   []escritura.Problem
	Secrets    []string // parecen guardar secretos: cada uno se confirma
	Allowed    []string // los ya confirmados
	Clobber    []string // quitan casi todo lo que había: cada uno se confirma
	Replace    []string // los ya confirmados
	Zone       *vbase.ZoneNote
	ZoneUnsure string
}

func (vm ReplaceVM) SaveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.CodigoEditarReemplazarTronco.T(ctx)
	}
	return textos.CodigoEditarProponerReempl.T(ctx)
}

func (vm ReplaceVM) MotiveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.CodigoEditarMotivoCambio.T(ctx)
	}
	return textos.CodigoEditarTituloPropuesta.T(ctx)
}

// Summary cuenta lo hallado.
func (vm ReplaceVM) Summary(ctx context.Context) string {
	if len(vm.Files) == 0 {
		return textos.CodigoEditarNadaReemplazar.T(ctx, vbase.At(vm.Tx))
	}
	return textos.CodigoEditarResumenReempl.T(ctx, textos.CodigoEditarCoincidencias.T(ctx, vm.Matches), textos.CodigoEditarArchivos.T(ctx, len(vm.Files)), vbase.At(vm.Tx))
}
