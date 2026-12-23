package vbase

import (
	"jighub/internal/fragmentos"
	"jighub/internal/web/ui"
	"time"
)

const FragmentsPath = "/fragmentos"

func FragmentHref(key string) string { return FragmentsPath + "/" + key }

// FragmentRow es un fragmento en una lista.
type FragmentRow struct {
	Href, Title, Description, Visibility, Owner string
	Files                                       int
	Updated                                     time.Time
	Hidden                                      bool
}

// FragmentListVM es «Tus fragmentos» o los públicos de un perfil.
type FragmentListVM struct {
	Page
	Owner      string // vacío: son los tuyos
	Rows       []FragmentRow
	Prev, Next string
}

// FragmentFormVM es crear o editar. Lo escrito se conserva si algo falla.
type FragmentFormVM struct {
	Page
	Edit        bool
	Action      string
	Back        string
	Description string
	Visibility  string
	Rev         int
	Files       []fragmentos.File
	CanAdd      bool
	Agent       bool
	Errors      []ui.FormError
}

func (vm FragmentFormVM) Input() fragmentos.Input {
	return fragmentos.Input{Description: vm.Description, Visibility: vm.Visibility, Files: vm.Files}
}

// FragmentFileVM es un archivo pintado.
type FragmentFileVM struct {
	Index    int
	Name     string
	Href     string // su página
	Raw      string
	Download string
	Size     int64
	Lang     string
	Lines    []string // HTML seguro, uno por línea
	Cols     int
	Rendered string  // markdown ya saneado
	Visor    *FileVM // tabla, cuaderno, JSON o mapa: los visores de código
	Switch   bool    // tiene vista y código
	Source   bool
}

// FragmentCommentVM es un comentario pintado.
type FragmentCommentVM struct {
	ID, Author, HTML  string
	Agent             bool
	At                time.Time
	Hidden, CanDelete bool
	CanUnhide         bool
	Report            string
}

// FragmentVM es la página de un fragmento.
type FragmentVM struct {
	Page
	F                                       fragmentos.Fragment
	Files                                   []FragmentFileVM
	Comments                                []FragmentCommentVM
	Single                                  bool // se mira un solo archivo
	CommentPage                             int  // qué página de comentarios se mira, desde 1
	MoreComments                            bool
	CanEdit, CanCopy, CanComment, CanUnhide bool
	OriginHref, OriginOwner                 string
	Report                                  string
}

// FragmentHistoryVM es la lista de versiones.
type FragmentHistoryVM struct {
	Page
	F         fragmentos.Fragment
	Versions  []fragmentos.Version
	CanDelete bool
}

// FragmentDiff es un archivo comparado entre dos versiones.
type FragmentDiff struct {
	Name, State    string // nuevo | eliminado | cambiado | igual
	Lines          []DiffLine
	Added, Removed int
	Hidden         int
}

// FragmentCompareVM compara dos versiones.
type FragmentCompareVM struct {
	Page
	F        fragmentos.Fragment
	From, To int
	Versions []fragmentos.Version
	Files    []FragmentDiff
}
