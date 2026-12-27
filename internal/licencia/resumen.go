package licencia

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Resumen dice en pocas palabras qué deja hacer una licencia conocida, qué pide y qué no da (como choosealicense.com). Es
// orientativo: manda el texto.
type Resumen struct{ Permite, Pide, NoDa []string }

type resumenTextos struct{ permite, pide, noDa []idioma.Texto }

var (
	libre    = []idioma.Texto{textos.EnjambreParteLicUsoComercial, textos.EnjambreParteLicModificar, textos.EnjambreParteLicDistribuir, textos.EnjambreParteLicUsoPrivado}
	patentes = []idioma.Texto{textos.EnjambreParteLicUsoComercial, textos.EnjambreParteLicModificar, textos.EnjambreParteLicDistribuir, textos.EnjambreParteLicUsoPrivado, textos.EnjambreParteLicPatentes}
	sinMas   = []idioma.Texto{textos.EnjambreParteLicGarantia, textos.EnjambreParteLicResponsabilidad}
)

var (
	conAviso   = textos.EnjambreParteLicConAviso
	conFuente  = textos.EnjambreParteLicConFuente
	conMisma   = textos.EnjambreParteLicConMisma
	conCambios = textos.EnjambreParteLicConCambios
)

var resumenes = map[string]resumenTextos{
	"MIT":          {libre, []idioma.Texto{conAviso}, sinMas},
	"ISC":          {libre, []idioma.Texto{conAviso}, sinMas},
	"BSD-2-Clause": {libre, []idioma.Texto{conAviso}, sinMas},
	"BSD-3-Clause": {libre, []idioma.Texto{conAviso}, sinMas},
	"0BSD":         {libre, nil, sinMas},
	"Unlicense":    {libre, nil, sinMas},
	"CC0-1.0":      {libre, nil, []idioma.Texto{textos.EnjambreParteLicGarantia, textos.EnjambreParteLicResponsabilidad, textos.EnjambreParteLicDerechosPatente, textos.EnjambreParteLicDerechosMarca}},
	"BSL-1.0":      {libre, []idioma.Texto{textos.EnjambreParteLicAvisoFuente}, sinMas},
	"Apache-2.0":   {patentes, []idioma.Texto{conAviso, conCambios}, []idioma.Texto{textos.EnjambreParteLicGarantia, textos.EnjambreParteLicResponsabilidad, textos.EnjambreParteLicDerechosMarca}},
	"MPL-2.0":      {patentes, []idioma.Texto{conAviso, conFuente, textos.EnjambreParteLicMismaArchivos}, []idioma.Texto{textos.EnjambreParteLicGarantia, textos.EnjambreParteLicResponsabilidad, textos.EnjambreParteLicDerechosMarca}},
	"GPL-2.0":      {libre, []idioma.Texto{conAviso, conCambios, conFuente, conMisma}, sinMas},
	"GPL-3.0":      {patentes, []idioma.Texto{conAviso, conCambios, conFuente, conMisma}, sinMas},
	"LGPL-3.0":     {patentes, []idioma.Texto{conAviso, conCambios, conFuente, textos.EnjambreParteLicMismaBiblioteca}, sinMas},
	"AGPL-3.0":     {patentes, []idioma.Texto{conAviso, conCambios, conFuente, conMisma, textos.EnjambreParteLicOfrecerRed}, sinMas},
}

// Resume es el resumen de la licencia spdx, si es una de las conocidas, en el idioma de ctx.
func Resume(ctx context.Context, spdx string) (Resumen, bool) {
	r, ok := resumenes[spdx]
	if !ok {
		return Resumen{}, false
	}
	say := func(list []idioma.Texto) []string {
		var out []string
		for _, t := range list {
			out = append(out, t.T(ctx))
		}
		return out
	}
	return Resumen{say(r.permite), say(r.pide), say(r.noDa)}, true
}
