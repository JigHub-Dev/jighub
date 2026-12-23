package vbase

import "github.com/a-h/templ"

func ActualRango(activo bool) templ.Attributes {
	if activo {
		return templ.Attributes{"aria-current": "true"}
	}
	return nil
}
