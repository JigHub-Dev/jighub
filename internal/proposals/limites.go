package proposals

// Los topes de una propuesta, los mismos en web, API, MCP y jh. Los de fábrica son MaxFiles, MaxFileBytes y MaxTotal; quien
// administra la instalación puede subirlos (JIGHUB_PROPOSAL_MAX_*), hasta un máximo duro y sin pasar de lo que cabe en
// tope.Heavy: con un tope que no cabe en memoria, la propuesta que lo alcanza se rechazaría siempre.

import (
	"context"
	"fmt"
	"strconv"
	"sync/atomic"

	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Máximos duros: lo más a lo que puede subir un tope la configuración.
const (
	HardMaxFiles     = 1000
	HardMaxFileBytes = 8 << 20
	HardMaxTotal     = 32 << 20
)

// Limits son los topes de una propuesta: archivos, bytes de cada uno y bytes de todos juntos.
type Limits struct{ Files, FileBytes, Total int }

var limits atomic.Pointer[Limits]

// CurrentLimits son los topes de esta instalación.
func CurrentLimits() Limits {
	if l := limits.Load(); l != nil {
		return *l
	}
	return Limits{Files: MaxFiles, FileBytes: MaxFileBytes, Total: MaxTotal}
}

// SetLimits fija los topes al arrancar y devuelve los que quedan. 0 deja el de fábrica; menos que el de fábrica, también (solo
// se suben); más que el máximo duro, el máximo duro; y el total no pasa de lo que se puede armar con pool bytes, el fondo de
// las peticiones (tope.Heavy.Max()).
func SetLimits(want Limits, pool int64) Limits {
	within := func(n, factory, hard int) int { return max(factory, min(n, hard)) }
	l := Limits{
		Files:     within(want.Files, MaxFiles, HardMaxFiles),
		FileBytes: within(want.FileBytes, MaxFileBytes, HardMaxFileBytes),
		Total:     within(want.Total, MaxTotal, HardMaxTotal),
	}
	// La inversa de weigh.
	fits := int(min((pool-32<<20)/10, HardMaxTotal))
	l.Total = max(MaxTotal, min(l.Total, fits))
	l.FileBytes = min(l.FileBytes, l.Total)
	limits.Store(&l)
	return l
}

// unknownSize es unknownInput con los topes de la instalación. De un derivado o de un parche puede salir todo lo que se haya
// subido el total, así que eso se aparta además: subir los topes no deja nada fuera de tope.Heavy.
func unknownSize() int { return unknownInput + CurrentLimits().Total - MaxTotal }

// maxStored es lo que puede guardar una versión: los archivos como quedarían y sus diffs.
func maxStored() int64 { return max(MaxStored, 2*int64(CurrentLimits().Total)) }

// maxHeld es lo que una petición puede llegar a tener leído: lo nuevo más lo que había en la base.
func maxHeld() int { return CurrentLimits().Total + 16<<20 }

// Phrase dice los topes antes de enviar, en el idioma de ctx.
func (l Limits) Phrase(ctx context.Context) string {
	return textos.RevisionUnionLimitesCaben.T(ctx, l.Files, size(int64(l.FileBytes)), size(int64(l.Total)))
}

// size es un tamaño como se le dice a la persona.
func size(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return strconv.FormatInt(n>>20, 10) + " MiB"
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return strconv.FormatInt((n+1023)>>10, 10) + " KiB"
}

func tooManyFiles(n int) error {
	most := CurrentLimits().Files
	return campoerr.Con(diTexto3(textos.RevisionUnionLimitesArchivos, most, n, n-most), campoerr.Dato{Field: "files", Max: most})
}

// fileTooBig: n es lo que pesa el archivo, o 0 si no se sabe.
func fileTooBig(path string, n int64) string {
	return fileTooBigIn(idioma.Con(context.Background(), "es"), path, n)
}

// fileTooBigIn es fileTooBig en el idioma de ctx.
func fileTooBigIn(ctx context.Context, path string, n int64) string {
	most := int64(CurrentLimits().FileBytes)
	over := ""
	if n > most {
		over = textos.RevisionUnionLimitesSobran.T(ctx, size(n-most))
	}
	return textos.RevisionUnionLimitesPesa.T(ctx, path, most>>10, over)
}
