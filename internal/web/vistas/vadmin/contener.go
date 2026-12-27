package vadmin

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/parte"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ContainStep es una cosa que contener. Con run está pendiente; con Done, hecha; con Why, no se hace y por qué.
type ContainStep struct {
	What, Href string
	Record     string `json:"-"` // Title y What en español, para la auditoría
	Why, Note  string
	Done       bool
	Run        func(context.Context) (note string, err error) `json:"-"`
}

// Pending dice si confirmar la hará.
func (x ContainStep) Pending() bool { return x.Run != nil }

// containState es cómo va un paso, antes y después de confirmar.
func containState(ctx context.Context, x ContainStep, ran bool) string {
	switch {
	case x.Done:
		return textos.OrgBHecho.T(ctx)
	case x.Pending():
		return textos.OrgBSeHara.T(ctx)
	case ran:
		return textos.OrgBSinHacer.T(ctx)
	}
	return textos.OrgBNoSeHara.T(ctx)
}

// ContainGroup son los pasos de la cuenta o de un proyecto.
type ContainGroup struct {
	ProjectV    uuid.UUID `json:"-"` // cero: la cuenta
	Title, Href string
	Missing     []string // lo que no se pudo leer
	Steps       []ContainStep
}

// ContainLanded es un cambio suyo que ya entró.
type ContainLanded struct {
	Project, Href, Motive string
	Tx, RevertedBy        uint64
	At                    time.Time
	RevertedHref          string
	RevertHref            string // vacío para quien no puede revertirlo desde aquí
}

// ContainTogether revierte de una vez varios cambios suyos de un proyecto.
type ContainTogether struct {
	Project, Href string
	Count, Left   int // Left: los que no caben en este lote
}

// ContainMore es un proyecto en el que entraron más cambios de los que se listan.
type ContainMore struct {
	Project, Href string
	Count         int
}

// ContainVM es la página.
type ContainVM struct {
	vbase.Page
	Form            vbase.SwarmReportVM
	Agent           string
	Report, Action  string
	AgentHref       string // su página: pausarlo y revocar sus credenciales
	Revert          string // todo lo suyo que sigue en pie, por tandas (revertir_agente.go)
	Period          parte.Period
	Groups          []ContainGroup
	Landed          []ContainLanded
	Together        []ContainTogether
	More            []ContainMore
	Reason, Alert   string
	Ran             bool
	DoneN, NotDoneN int
	Omitted         int
}

// PendingCount es cuántos pasos hará la confirmación.
func (vm ContainVM) PendingCount() int {
	n := 0
	for _, g := range vm.Groups {
		for _, x := range g.Steps {
			if x.Pending() {
				n++
			}
		}
	}
	return n
}
