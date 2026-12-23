package vbase

import (
	"github.com/a-h/templ"
	"jighub/internal/jobs"
)

// copyPoll vuelve a pedir el estado mientras la copia espera.
func CopyPoll(vm CopyStateVM) templ.Attributes {
	if !vm.Waiting {
		return nil
	}
	return templ.Attributes{"hx-get": vm.Self, "hx-trigger": "every 3s", "hx-select": "#copia", "hx-swap": "morph:outerHTML", "hx-target": "this", "data-pausa-oculta": true}
}

// CopyStateVM es la página de una copia en cola.
type CopyStateVM struct {
	Page    Page
	Ref     ProjectRef
	Self    string
	Waiting bool
	Result  jobs.CopyResult
}
