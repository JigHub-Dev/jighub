package web

import (
	"context"
	"fmt"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Lo que se dice de «jig git upload» antes de que alguien lo corra: los topes y, en los primeros pasos, cada rechazo con su
// arreglo. jighub no se entera de una subida rechazada (el motivo sale en la terminal), así que solo puede decirlo por delante.

// uploadTopes son los topes de «jig git upload» en esta instalación; 0 es «no se sabe» o «sin tope». A un proyecto vacío
// jig deja fuera y nombra lo que no es código (grande, compilado o generado) en lugar de rechazar la subida, y no mira el
// tope de confirmaciones. SubidaMB no es del total de una historia: es del paquete de git, que solo va sobre cambios hechos
// en jighub.
type uploadTopes struct {
	SubidaMB, ArchivoMB      int64
	Archivos, Confirmaciones int64
}

// configTopes son los de un jigd que no los anuncia: los de la configuración (JIGHUB_LAND_MAX_MB y JIGHUB_MAX_FILES, que pone el
// mismo despliegue que escribe jigd.toml) y los de fábrica de jig, que ningún despliegue de jighub cambia. Sin el primero no
// se dice nada del paquete.
func configTopes(landMB, maxFiles int64) uploadTopes {
	return uploadTopes{SubidaMB: landMB, ArchivoMB: jigd.UploadFileBytes >> 20, Archivos: maxFiles, Confirmaciones: jigd.UploadCommits}
}

// gitUploadTopes son los que anuncia jigd (`ping`, jig @354) y, si no los anuncia, los de la configuración.
func (s *Server) gitUploadTopes(ctx context.Context) uploadTopes {
	if l, err := s.jd.UploadLimits(ctx); err == nil && l != nil {
		return uploadTopes{SubidaMB: l.LandMaxBytes >> 20, ArchivoMB: l.MaxFileBytes >> 20, Archivos: l.FilesPerProject, Confirmaciones: l.PushCommits}
	}
	return configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles)
}

// topeCifra escribe 15000 como «15 000» en español, y en inglés con la coma de millares.
func topeCifra(ctx context.Context, n int64) string {
	if idioma.Actual(ctx) != idioma.ES {
		return idioma.Numero(ctx, int(n))
	}
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s %03d", topeCifra(ctx, n/1000), n%1000)
}

// uploadCaps es la frase con los topes, la de los primeros pasos y la de la ayuda.
func uploadCaps(ctx context.Context, t uploadTopes) string {
	out := textos.EnjambreAccesoSubidaArchivos.T(ctx, t.ArchivoMB)
	if t.Archivos > 0 {
		out = textos.EnjambreAccesoSubidaProyecto.T(ctx, topeCifra(ctx, t.Archivos)) + out
	}
	return out
}

// uploadTroubles son los rechazos de jig (gitupload.rs, landfilter.rs y git_cmd.rs de jig) con los topes de esta instalación.
// Las frases de Dice son trozos de los mensajes de jig, para reconocerlos: van como los dice jig.
func uploadTroubles(ctx context.Context, t uploadTopes) []vbase.UploadTrouble {
	big := fmt.Sprintf("%dM", t.ArchivoMB)
	out := []vbase.UploadTrouble{{Que: textos.EnjambreAccesoSubidaGrandeQue.T(ctx, t.ArchivoMB),
		Dice:    "quedaron fuera", // idioma: no
		Arreglo: textos.EnjambreAccesoSubidaGrandeArreglo.T(ctx),
		Orden:   "git filter-repo --strip-blobs-bigger-than " + big}}
	if t.Archivos > 0 {
		out = append(out, vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaMuchosQue.T(ctx, topeCifra(ctx, t.Archivos)),
			Dice:    "un proyecto no admite más", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaMuchosArreglo.T(ctx),
			Orden:   textos.EnjambreAccesoSubidaCarpeta.T(ctx)})
	}
	if t.SubidaMB > 0 {
		out = append(out, vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaPesoQue.T(ctx, t.SubidaMB),
			Dice:    "el máximo por subida es", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaPesoArreglo.T(ctx),
			Orden:   textos.EnjambreAccesoSubidaRama.T(ctx)})
	}
	out = append(out, vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaConfirmacionesQue.T(ctx, topeCifra(ctx, t.Confirmaciones)),
		Dice:    "entran como mucho", // idioma: no
		Arreglo: textos.EnjambreAccesoSubidaConfirmacionesArreglo.T(ctx),
		Orden:   textos.EnjambreAccesoSubidaRamaHasta.T(ctx, t.Confirmaciones)})
	return append(out,
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaSuperficialQue.T(ctx), Dice: "es un clon superficial", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaSuperficialArreglo.T(ctx), Orden: "git fetch --unshallow"},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaClavesQue.T(ctx),
			Dice:    "quedaron fuera", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaClavesArreglo.T(ctx)},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaNoVacioQue.T(ctx), Dice: "no es un avance directo del tronco", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaNoVacioArreglo.T(ctx)},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaPermisoQue.T(ctx), Dice: "el token no tiene el alcance", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaPermisoArreglo.T(ctx)},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaAprobacionQue.T(ctx), Dice: "pide la aprobación de una persona", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaAprobacionArreglo.T(ctx)},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaEspacioQue.T(ctx), Dice: "el contenido descomprimido pasa de", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaEspacioArreglo.T(ctx)},
		vbase.UploadTrouble{Que: textos.EnjambreAccesoSubidaRepetidaQue.T(ctx), Dice: "ya se rechazó hace poco", // idioma: no
			Arreglo: textos.EnjambreAccesoSubidaRepetidaArreglo.T(ctx)},
	)
}
