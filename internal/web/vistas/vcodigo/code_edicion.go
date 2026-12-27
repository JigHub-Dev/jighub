package vcodigo

import (
	"context"
	"path"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const (
	MaxEditBody   = 8 << 20 // cuerpo del formulario: 1 MiB de texto con saltos codificados ocupa hasta 6 MiB
	MaxEditMotive = 200     // caracteres del motivo (también el título de una propuesta)
	MaxEditNotes  = 20000   // caracteres de las notas
	EditSaveMax   = 30      // guardados por persona en la ventana
	EditViewMax   = 120     // vistas previas por persona en la ventana
	EditPostMax   = 720     // formularios del editor por persona en la ventana, sea cual sea su acción
	EditWindow    = 10 * time.Minute
	EditBigBody   = 256 << 10 // desde aquí un formulario espera turno: pocos a la vez en toda la instalación
	EditFieldsMax = 128 << 10 // ruta, motivo y notas juntos (bytes), muy por encima de lo que se acepta guardar
	EditHashMax   = 4 + 128   // la huella más larga que admite validHash («jig:» y 128)

	// Lo que cuenta cada limitador, para su aviso.
	EditSaves    = "guardados"
	EditViews    = "páginas y comparaciones de edición"
	PreviewTries = "vistas previas"
)

// editSnap es un archivo tal como está en un @N.
type EditSnap struct {
	Exists  bool
	Kind    string // file | dir | symlink
	Size    int64
	Exec    bool
	Content []byte // vacío si pesa más que maxEditBytes
	Stamp   string // huella: SHA-256 del contenido o, si no se lee, «jig:» y el hash de `cat`
	TooBig  bool
}

// Text dice si el archivo se puede editar como texto.
func (e EditSnap) Text() bool {
	return e.Exists && e.Kind == "file" && !e.TooBig && EditableText(e.Content) == ""
}

// editErr es un fallo con el texto y el estado HTTP con que se le dice a la persona.
type EditErr struct {
	Msg    string
	Status int
}

func (e *EditErr) Error() string { return e.Msg }

// EditConflict es el choque entre lo que se abrió, lo que hay ahora en el tronco y lo que escribió la persona.
type EditConflict struct {
	Base, Tip         uint64
	Gone              bool             // el archivo ya no existe en la punta (lo borraron o lo movieron)
	Same              bool             // el tronco ya tiene exactamente el texto de la persona
	Merged            bool             // los dos cambios se combinaron sin choques
	Theirs            []vbase.DiffLine // lo que cambió el tronco: @base → punta
	TheirsAdded       int
	TheirsRemoved     int
	Yours             []vbase.DiffLine // lo que cambió la persona: @base → su texto
	YoursAdded        int
	YoursRemoved      int
	Hidden            int    // líneas de diff que no caben
	Current           string // el archivo en la punta (para copiar de ahí)
	HistoryHref       string
	CurrentTooBigNote bool
}

// EditVM es el editor y la vista previa de cambios.
type EditVM struct {
	vbase.Page
	// markMissing avisa en la vista previa de las imágenes del proyecto que aún no existen en el @N.
	MarkMissing func(tx uint64, html string) string `json:"-"`
	// sinEdConfig da las carpetas de una ruta sin `.editorconfig`, para que la isla no las pida (y no deje 404).
	SinEdConfig func(rel string) []string `json:"-"`
	Mode        string                    // editar | crear
	Tab         string                    // editar | cambios
	Action      string
	RefBase     string // «/organización/proyecto», para las direcciones de la vista previa
	Tip         uint64
	Base        uint64
	Hash        string
	Orig        string
	Path        string
	EOL         string
	Exec        bool
	Mixed       bool
	Content     string
	Motive      string
	Notes       string
	Direct      bool   // guardar entra al tronco; si no, crea una propuesta
	ProposeTo   string // en un derivado, el original: «Proponer para revisión» de aquí no le llega
	Alert       string
	Zone        *vbase.ZoneNote
	ZoneUnsure  string // no se pudo saber de alguna ruta: se trata como si hubiera zona
	Diff        []vbase.DiffLine
	Added       int
	Removed     int
	Hidden      int
	CellDiff    string // en «Cambios» de un CSV, un TSV o un cuaderno: la comparación por celdas, escrita
	Renamed     bool
	Conflict    *EditConflict
	FileHref    string // el archivo en la punta (vacío si es nuevo)
	CancelHref  string
	// SoleApprover pide confirmar antes de proteger una zona donde solo aprueba una persona (zonas_aviso.go).
	SoleApprover bool
	// Clobber son los archivos que jig frenó por quitar casi todo lo que había: se confirman con una casilla. ZoneConfirmed
	// conserva la confirmación de la zona, que venía en el mismo envío.
	Clobber       []jigd.Clobbered
	ZoneConfirmed bool
	// SecretPath es la ruta que parece traer una clave: guardar pide marcar que no lo es.
	SecretPath string
	// SecretConfirmed conserva esa marca cuando el mismo envío pide además confirmar un reemplazo.
	SecretConfirmed string
}

func (vm EditVM) Heading(ctx context.Context) string {
	name := vm.Orig
	if name == "" {
		name = vm.Path
	}
	if vm.Mode == "crear" {
		return textos.CodigoEditarCrearUnArchivo.T(ctx)
	}
	return textos.CodigoEditarEditarQue.T(ctx, path.Base(name))
}

// NoEditorConfig son las carpetas de la ruta del editor sin `.editorconfig`.
func (vm EditVM) NoEditorConfig() []string {
	if vm.SinEdConfig == nil {
		return nil
	}
	return vm.SinEdConfig(vm.Path)
}

func (vm EditVM) SaveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.CodigoEditarGuardarTronco.T(ctx)
	}
	return textos.CodigoEditarProponerCambio.T(ctx)
}

func (vm EditVM) MotiveLabel(ctx context.Context) string {
	if vm.Direct {
		return textos.CodigoEditarMotivoCambio.T(ctx)
	}
	return textos.CodigoEditarTituloPropuesta.T(ctx)
}

// EditDoneVM es la página de un cambio que una zona protegida retuvo.
type EditDoneVM struct {
	vbase.Page
	Approval      string
	ApprovalsHref string
	CanApprove    bool
	TroncoHref    string
	BackHref      string
	What          string
}
