package vcodigo

import (
	"github.com/a-h/templ"
	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// PieceOpt es una pieza que se puede elegir en el formulario.
type PieceOpt struct {
	Key, Title, Hint string
	Checked          bool
}

// MigrateFormVM es el formulario «Migrar desde GitHub».
type MigrateFormVM struct {
	vbase.Page
	Origin string
	Label  string
	Terms  MigrateTerms
	Server bool // el origen admite una instalación propia: el formulario pide su dirección
	Val    map[string]string
	Pieces []PieceOpt
	Closed bool
	Error  string
}

// MigStep es una pieza con su estado y lo que lleva.
type MigStep struct {
	Piece    string
	Title    string
	State    string // hecho, curso, pendiente, fallo, espera, omitida
	Detail   string
	Counts   string
	Error    string
	Notes    int
	Percent  int  // 0 si no se sabe
	Progress bool // se sabe cuánto lleva: la pieza tiene barra propia
}

// MigNote es algo que quedó sin enlazar o sin traer.
type MigNote struct {
	Piece, PieceTitle, Ref, Message, Body, URL string
}

// MigLine es una línea de la bitácora.
type MigLine struct {
	At   time.Time
	Text string
}

// MigrationVM es la página (y el panel que se actualiza solo) de una migración.
type MigrationVM struct {
	vbase.Page
	M           store.Migration
	Label       string
	Source      string
	Live        bool
	Steps       []MigStep
	Percent     int
	Notes       []MigNote
	Pending     *migrate.Pending // lo que sigue apuntando al origen; nil mientras corre o para quien no ajusta el proyecto
	Log         []MigLine
	ProjectHref string
	CanCancel   bool
	CanResume   bool
	Href        string
	PollHref    string
	Panel       bool
}

// migPollAttrs hace que el panel se pida solo cada segundo mientras la migración sigue viva; terminada, deja de pedirse.
func migPollAttrs(vm MigrationVM) templ.Attributes {
	if !vm.Live {
		return nil
	}
	return templ.Attributes{"hx-get": vm.PollHref, "hx-trigger": "every 1s", "hx-swap": "morph:outerHTML", "data-pausa-oculta": true}
}

func migIcon(state string) string {
	switch state {
	case "hecho":
		return "circle-check"
	case "curso":
		return "loader"
	case "fallo":
		return "circle-x"
	case "espera":
		return "clock"
	}
	return "circle-dashed"
}

func migPill(state string) (kind, label string) {
	switch state {
	case migrate.StDone:
		return "ok", "Lista"
	case migrate.StFailed:
		return "peligro", "Falló"
	case migrate.StCanceled:
		return "neutro", "Cancelada"
	case migrate.StQueued:
		return "aviso", "En cola"
	case migrate.StWaiting:
		return "aviso", "Esperando al origen"
	}
	return "accion", "En curso"
}
