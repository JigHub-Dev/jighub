package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// FullName es como se nombra un proyecto fuera de sus propias páginas (avisos, «Avisos», búsquedas, paleta):
// «organización/proyecto», para que dos «app» de dueños distintos no se confundan.
func FullName(orgSlug, projectSlug string) string { return orgSlug + "/" + projectSlug }

// TrunkSlug escribe el nombre de un tronco como un solo segmento de ruta.
func TrunkSlug(name string) string { return strings.ReplaceAll(name, "/", "~") }

// TrunkChangeHref es el enlace a un cambio de un tronco que no es el principal: no tiene página de cambio (la conversación y la
// revisión viven en el índice del principal), así que lleva a lo que cambió (`tronco@N-1..N`).
func TrunkChangeHref(base, trunk string, tx uint64) string {
	prev := tx
	if tx > 0 {
		prev = tx - 1
	}
	return base + "/comparar/" + TrunkSlug(trunk) + "@" + strconv.FormatUint(prev, 10) + ".." + strconv.FormatUint(tx, 10)
}

// NombreVisible es un nombre de jig (de agente o de carril: texto libre) tal como se pinta: lo que no se ve o cambia el orden de
// lectura sale como su código, para que un nombre no se haga pasar por otro. Quitarlo los dejaría iguales.
func NombreVisible(nombre string) string {
	if !strings.ContainsFunc(nombre, udiff.HiddenRune) {
		return nombre
	}
	var b strings.Builder
	for _, r := range nombre {
		if udiff.HiddenRune(r) {
			fmt.Fprintf(&b, "⟨U+%04X⟩", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SystemSignature es como firma el motor lo que hace solo, como revertir lo que rompe las pruebas: nadie puede usar ese nombre.
const SystemSignature = "jigd"

// Firma es cómo se enseña quién firmó un cambio: el nombre visible, o «el sistema» cuando lo hizo el motor solo.
func Firma(ctx context.Context, nombre string) string {
	if nombre == SystemSignature {
		return textos.RevisionAgentesAutoriaSistema.T(ctx)
	}
	return NombreVisible(nombre)
}
