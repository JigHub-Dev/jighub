package vbase

import (
	"fmt"
	"jighub/internal/community"
)

// MyWatchesVM es el dato de la pantalla.
type MyWatchesVM struct {
	Page           Page
	Rows           []MyWatchRow
	Total, PageNum int
	Prev, Next     string
	Back           string
	Hidden         int // observados que ahora no puede leer
	CanClean       bool
	Releases       []MyReleaseRow // versiones y marcadores que vigila, en lo que puede leer
}

// MyReleaseRow es un proyecto del que le avisan de versiones o marcadores.
type MyReleaseRow struct{ Project, Href, What string }

// MyWatchRow es una fila.
type MyWatchRow struct{ Value, Project, Href, Level string }

func (vm MyWatchesVM) totalLine() string {
	if vm.Total == 1 {
		return "1 proyecto"
	}
	return fmt.Sprintf("%d proyectos", vm.Total)
}

func (vm MyWatchesVM) hiddenLine() string {
	if vm.Hidden == 1 {
		return "Observas 1 proyecto que ahora no puedes leer."
	}
	return fmt.Sprintf("Observas %d proyectos que ahora no puedes leer.", vm.Hidden)
}

// myWatchLevels son los niveles, en el orden del desplegable.
var MyWatchLevels = []struct{ Key, Label string }{
	{community.WatchExceptions, "Solo lo importante"},
	{community.WatchAll, "Todo"},
	{community.WatchNone, "Nada (silencio)"},
}
