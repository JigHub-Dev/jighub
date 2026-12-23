package terminal

import "jighub/internal/terminalid"

// comoReponer dice cómo recuperar sin jig el @N que se deshizo con @reversion en tronco ("" principal): revertir la reversión lo
// repone tal cual, y la API lo admite como cualquier otra (salvo si el proyecto exige revisión en principal: va por propuesta).
func (p *peticion) comoReponer(sangria, proyecto, tronco string, tx, reversion uint64) {
	yo, o := terminalid.Nombre, linea(proyecto)
	enTronco := ""
	if tronco != "" && tronco != "principal" {
		enTronco = " --tronco " + linea(tronco)
	}
	p.di("%sPara reponerlo tal cual: %s revertir %s @%s%s (sin --confirmar solo dice qué pasaría).", sangria, yo, o, n10(reversion), enTronco)
	p.di("%sSi hay que corregirlo: %s cambio ver %s @%s%s --diff, y súbelo corregido con «%s escribir».", sangria, yo, o, n10(tx), enTronco, yo)
}
