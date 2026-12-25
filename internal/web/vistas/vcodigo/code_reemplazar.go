package vcodigo

import (
	"fmt"
	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/reemplazo"
	"jighub/internal/web/vistas/vbase"
	"strings"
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

func (vm ReplaceVM) SaveLabel() string {
	if vm.Direct {
		return "Reemplazar en el tronco"
	}
	return "Proponer el reemplazo"
}

func (vm ReplaceVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Summary cuenta lo hallado.
func (vm ReplaceVM) Summary() string {
	if len(vm.Files) == 0 {
		return "No hay nada que reemplazar en " + vbase.At(vm.Tx) + "."
	}
	return fmt.Sprintf("%s en %s, sobre %s.", vbase.Plural(vm.Matches, "coincidencia", "coincidencias"), vbase.Plural(len(vm.Files), "archivo", "archivos"), vbase.At(vm.Tx))
}
