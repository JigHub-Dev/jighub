package vcodigo

import (
	"context"
	"github.com/a-h/templ"
	"jighub/internal/migrate"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	LeftOut     *migrate.LeftOut // lo que la subida del código dejó fuera; nil si nada o para quien no ajusta el proyecto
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

func migPill(ctx context.Context, state string) (kind, label string) {
	switch state {
	case migrate.StDone:
		return "ok", textos.EntregaDMigStateDone.T(ctx)
	case migrate.StFailed:
		return "peligro", textos.EntregaDMigStateFailed.T(ctx)
	case migrate.StCanceled:
		return "neutro", textos.EntregaDMigStateCanceled.T(ctx)
	case migrate.StQueued:
		return "aviso", textos.EntregaDMigStateQueued.T(ctx)
	case migrate.StWaiting:
		return "aviso", textos.EntregaDMigStateWaiting.T(ctx)
	}
	return "accion", textos.EntregaDMigStateRunning.T(ctx)
}
