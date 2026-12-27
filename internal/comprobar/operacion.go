package comprobar

// Lo que depende de haber funcionado un tiempo: respaldos, edad de la clave de firma, trabajos que se rindieron y versión.

import (
	"context"
	"time"

	"jighub/internal/textos"
)

// Respaldos juzga lo que dice la carpeta de estado de los respaldos. conocida: hay carpeta que leer; ultimo cero: no consta
// ningún respaldo completo.
func Respaldos(conocida bool, ultimo time.Time, atrasado, fallido, restauracionFallida bool) Resultado {
	linea := func(e Estado, detalle, remedio Frase) Resultado {
		return Linea(e, textos.DiagNomRespaldos.T, detalle, remedio)
	}
	remedio := Frase(textos.DiagRespaldosRemedio.T)
	cuando := ultimo.UTC().Format("2006-01-02 15:04") + " UTC"
	switch {
	case !conocida:
		return linea(Aviso, textos.DiagRespaldosNoSabe.T, textos.DiagRespaldosNoSabeR.T)
	case fallido:
		return linea(Mal, textos.DiagRespaldosFallido.T, remedio)
	case restauracionFallida:
		return linea(Mal, textos.DiagRespaldosRestaura.T, remedio)
	case ultimo.IsZero():
		return linea(Aviso, textos.DiagRespaldosNinguno.T, remedio)
	case atrasado:
		return linea(Aviso, func(c context.Context) string { return textos.DiagRespaldosViejo.T(c, cuando) }, remedio)
	}
	return linea(Bien, func(c context.Context) string { return textos.DiagRespaldosUltimo.T(c, cuando) }, nil)
}

// ClaveFirma juzga la clave con la que se firman los tokens que valida jigd. creada cero: todavía no hay.
func ClaveFirma(creada, ahora time.Time, maxima time.Duration) Resultado {
	if creada.IsZero() {
		return Linea(Aviso, textos.DiagNomClaveFirma.T, textos.DiagFirmaNoHay.T, textos.DiagFirmaNoHayRemedio.T)
	}
	edad := ahora.Sub(creada)
	e, dias := Bien, int(edad.Hours()/24)
	var remedio Frase
	if edad > maxima {
		e, remedio = Aviso, textos.DiagFirmaRemedio.T
	}
	return Linea(e, textos.DiagNomClaveFirma.T, func(c context.Context) string { return textos.DiagFirmaActiva.T(c, dias) }, remedio)
}

// Descartados avisa de los trabajos de fondo que agotaron sus intentos en el último día.
func Descartados(n int64) Resultado {
	if n > 0 {
		return Linea(Aviso, textos.DiagNomTrabajos.T, func(c context.Context) string { return textos.DiagTrabajosN.T(c, n) }, textos.DiagTrabajosRemedio.T)
	}
	return Linea(Bien, textos.DiagNomTrabajos.T, textos.DiagTrabajosNinguno.T, nil)
}

// Version dice qué versión corre y, con la publicada a mano, si hay una posterior.
func Version(corre, publicada, notas string, hayNueva bool) Resultado {
	e, detalle := Bien, Igual(corre)
	var remedio Frase
	switch {
	case hayNueva:
		e = Aviso
		detalle = func(c context.Context) string { return textos.DiagVersionNueva.T(c, publicada, corre) }
		remedio = func(c context.Context) string { return textos.DiagVersionNuevaRem.T(c, notas) }
	case publicada != "":
		detalle = func(c context.Context) string { return textos.DiagVersionPublicada.T(c, corre, publicada) }
	}
	return Linea(e, textos.DiagNomVersion.T, detalle, remedio)
}
