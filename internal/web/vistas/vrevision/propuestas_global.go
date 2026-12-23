package vrevision

import (
	"github.com/a-h/templ"
	"github.com/google/uuid"
	"jighub/internal/proposals"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

const (
	PropTabReview = "revisar"
	PropTabMine   = "mias"
	PropTabAll    = "todas"
)

// PropGlobalVM es el dato de `/propuestas`.
type PropGlobalVM struct {
	Page     vbase.Page
	Tab      string
	State    string // open | merged | closed (en «por revisar», siempre open)
	Items    []proposals.AcrossItem
	Projects map[uuid.UUID]vbase.ProjectRef
	N, Pages int // la página que se ve y cuántas hay
	Total    int
	Asked    map[proposals.ProposalRef]bool   // las que te pidieron revisar y no has comentado
	Auto     map[uuid.UUID]bool               // las que esperan para unirse solas («Unir cuando pase»)
	Marks    map[uuid.UUID]proposals.ListMark // cómo van las comprobaciones de las abiertas
	Refs     map[uuid.UUID]templ.Component    // referencias automáticas de cada título
}

func propGlobalHref(tab, state string, page int) string {
	h := "/propuestas?ver=" + tab
	if tab != PropTabReview && state != proposals.StateOpen {
		h += "&estado=" + state
	}
	if page > 1 {
		h += "&pagina=" + strconv.Itoa(page)
	}
	return h
}
