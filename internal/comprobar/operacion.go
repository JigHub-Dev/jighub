package comprobar

// Lo que depende de haber funcionado un tiempo: respaldos, edad de la clave de firma, trabajos que se rindieron y versión.

import (
	"fmt"
	"time"
)

// Respaldos juzga lo que dice la carpeta de estado de los respaldos. conocida: hay carpeta que leer; ultimo cero: no consta
// ningún respaldo completo.
func Respaldos(conocida bool, ultimo time.Time, atrasado, fallido, restauracionFallida bool) Resultado {
	r := Resultado{Nombre: "Respaldos"}
	const remedio = "mira la tarea de respaldo y su registro (lanzar uno a mano con contenedores: deploy/respaldar.sh)" // idioma: no
	cuando := ultimo.UTC().Format("2006-01-02 15:04") + " UTC"
	switch {
	case !conocida:
		r.Estado, r.Detalle = Aviso, "jighub no sabe si hay respaldos: no tiene dónde leer la marca del último" // idioma: no
		r.Remedio = "define JIGHUB_BACKUP_STATUS_DIR, o comprueba por otro lado que se respalda" // idioma: no
	case fallido:
		r.Estado, r.Detalle, r.Remedio = Mal, "el último intento de respaldo no terminó bien", remedio // idioma: no
	case restauracionFallida:
		r.Estado, r.Detalle, r.Remedio = Mal, "la última restauración de prueba falló", remedio // idioma: no
	case ultimo.IsZero():
		r.Estado, r.Detalle, r.Remedio = Aviso, "no consta ningún respaldo completo", remedio // idioma: no
	case atrasado:
		r.Estado, r.Detalle, r.Remedio = Aviso, "el último completo es viejo, del "+cuando, remedio // idioma: no
	default:
		r.Detalle = "último completo del " + cuando // idioma: no
	}
	return r
}

// ClaveFirma juzga la clave con la que se firman los tokens que valida jigd. creada cero: todavía no hay.
func ClaveFirma(creada, ahora time.Time, maxima time.Duration) Resultado {
	r := Resultado{Nombre: "Clave de firma"} // idioma: no
	if creada.IsZero() {
		r.Estado, r.Detalle = Aviso, "todavía no hay ninguna activa (la crea «serve»)" // idioma: no
		r.Remedio = "si jighub ya está en marcha, «jighub admin rotar-claves»" // idioma: no
		return r
	}
	edad := ahora.Sub(creada)
	r.Detalle = fmt.Sprintf("activa, con %d días", int(edad.Hours()/24)) // idioma: no
	if edad > maxima {
		r.Estado, r.Remedio = Aviso, "debería haberse rotado sola: mira el registro, o «jighub admin rotar-claves»" // idioma: no
	}
	return r
}

// Descartados avisa de los trabajos de fondo que agotaron sus intentos en el último día.
func Descartados(n int64) Resultado {
	r := Resultado{Nombre: "Trabajos de fondo", Detalle: "ninguno descartado en las últimas 24 horas"} // idioma: no
	if n > 0 {
		r.Estado, r.Detalle = Aviso, fmt.Sprintf("descartados en las últimas 24 horas: %d", n) // idioma: no
		r.Remedio = "«jighub admin colas» enseña el error de cada uno y los reintenta" // idioma: no
	}
	return r
}

// Version dice qué versión corre y, con la publicada a mano, si hay una posterior.
func Version(corre, publicada, notas string, hayNueva bool) Resultado {
	r := Resultado{Nombre: "Versión", Detalle: corre} // idioma: no
	switch {
	case hayNueva:
		r.Estado, r.Detalle = Aviso, "hay una versión nueva: "+publicada+" (corre "+corre+")" // idioma: no
		r.Remedio = "actualiza (con contenedores, deploy/actualizar.sh); notas: " + notas // idioma: no
	case publicada != "":
		r.Detalle = corre + " (publicada: " + publicada + ")"
	}
	return r
}
