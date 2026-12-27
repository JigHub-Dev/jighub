package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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

func (vm MyWatchesVM) totalLine(ctx context.Context) string {
	return textos.EnjambreAccesoObsProyectos.T(ctx, vm.Total)
}

func (vm MyWatchesVM) hiddenLine(ctx context.Context) string {
	return textos.EnjambreAccesoObsOcultos.T(ctx, vm.Hidden)
}

// myWatchLevels son los niveles, en el orden del desplegable.
var MyWatchLevels = []struct {
	Key   string
	Label idioma.Texto
}{
	{community.WatchExceptions, textos.EnjambreAccesoObsImportante},
	{community.WatchAll, textos.EnjambreAccesoObsTodo},
	{community.WatchNone, textos.EnjambreAccesoObsNada},
}
