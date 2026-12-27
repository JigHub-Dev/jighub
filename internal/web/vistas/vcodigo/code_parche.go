package vcodigo

import (
	"context"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// PatchVM es la página «Aplicar un parche».
type PatchVM struct {
	vbase.Page
	Action, RefBase string
	Direct          bool
	Text            string // lo escrito en el cuadro
	Packed          string // el parche ya recibido, en base64: conserva sus bytes entre la vista previa y la confirmación
	Base            uint64 // el @N de la vista previa
	Motive, Notes   string
	Alert           string
	Problems        []string
	Secrets         []string // parecen guardar claves: cada uno se confirma
	Allowed         []string
	Previewed       bool
	Files           []PatchFile
	Zone            *vbase.ZoneNote
	ZoneUnsure      string
}

// PatchFile es un archivo de la vista previa.
type PatchFile struct {
	Path, OldPath, Op string
	Added, Removed    int
	Diff              []vbase.DiffLine
	Hidden            int
	Omitted           bool
}

// Label es el nombre del archivo como se enseña.
func (f PatchFile) Label() string {
	if f.OldPath != "" && f.OldPath != f.Path {
		return f.OldPath + " → " + f.Path
	}
	return f.Path
}

// Verb dice qué le pasa al archivo.
func (f PatchFile) Verb(ctx context.Context) string {
	switch f.Op {
	case "add":
		return textos.CodigoEditarNuevo.T(ctx)
	case "delete":
		return textos.CodigoEditarSeBorra.T(ctx)
	case "rename":
		return textos.CodigoEditarCambiaNombre.T(ctx)
	}
	return textos.CodigoEditarCambia.T(ctx)
}
