package web

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/jigd"
)

// Lo que se dice de «jig git upload» antes de que alguien lo corra: los topes y, en los primeros pasos, cada rechazo con su
// arreglo. jighub no se entera de una subida rechazada (el motivo sale en la terminal), así que solo puede decirlo por delante.

// uploadTopes son los topes de «jig git upload» en esta instalación; 0 es «no se sabe» o «sin tope».
type uploadTopes struct {
	SubidaMB, ArchivoMB      int64
	Archivos, Confirmaciones int64
	// DejaFuera: al subir a un proyecto vacío, jig deja fuera y nombra lo que no es código (grande, compilado o generado) en
	// lugar de rechazar la subida, y no mira el tope de confirmaciones.
	DejaFuera bool
}

// configTopes son los de un jigd que no los anuncia: los de la configuración (JIGHUB_LAND_MAX_MB y JIGHUB_MAX_FILES, que pone el
// mismo despliegue que escribe jigd.toml) y los de fábrica de jig, que ningún despliegue de jighub cambia. Sin el primero no
// se promete ningún tope por subida.
func configTopes(landMB, maxFiles int64) uploadTopes {
	return uploadTopes{SubidaMB: landMB, ArchivoMB: jigd.UploadFileBytes >> 20, Archivos: maxFiles, Confirmaciones: jigd.UploadCommits}
}

// gitUploadTopes son los que anuncia jigd (`ping`, jig @354) y, si no los anuncia, los de la configuración.
func (s *Server) gitUploadTopes(ctx context.Context) uploadTopes {
	if l, err := s.jd.UploadLimits(ctx); err == nil && l != nil {
		return uploadTopes{SubidaMB: l.LandMaxBytes >> 20, ArchivoMB: l.MaxFileBytes >> 20, Archivos: l.FilesPerProject, Confirmaciones: l.PushCommits, DejaFuera: true}
	}
	return configTopes(s.cfg.LandMaxMB, s.cfg.MaxFiles)
}

// topeCifra escribe 15000 como «15 000».
func topeCifra(n int64) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprintf("%s %03d", topeCifra(n/1000), n%1000)
}

// uploadCaps es la frase con los topes, la de los primeros pasos y la de la ayuda.
func uploadCaps(t uploadTopes) string {
	var caps []string
	if t.SubidaMB > 0 {
		caps = append(caps, fmt.Sprintf("%d MB por subida", t.SubidaMB))
	}
	if t.Archivos > 0 {
		caps = append(caps, topeCifra(t.Archivos)+" archivos por proyecto")
	}
	if !t.DejaFuera {
		caps = append(caps, fmt.Sprintf("%d MB por archivo", t.ArchivoMB), topeCifra(t.Confirmaciones)+" confirmaciones")
	}
	var out []string
	if last := len(caps) - 1; last == 0 {
		out = append(out, "Admite hasta "+caps[0]+".")
	} else if last > 0 {
		out = append(out, "Admite hasta "+strings.Join(caps[:last], ", ")+" y "+caps[last]+".")
	}
	if t.DejaFuera && t.ArchivoMB > 0 {
		out = append(out, fmt.Sprintf("Los archivos de más de %d MB no entran: se quedan fuera y la orden los nombra.", t.ArchivoMB))
	}
	return strings.Join(out, " ")
}

// uploadTrouble es un tropiezo de «jig git upload»: qué pasa, lo que dice la terminal, cómo se arregla y la orden que ayuda.
type uploadTrouble struct {
	Que, Dice, Arreglo, Orden string
}

// uploadTroubles son los rechazos de jig (gitupload.rs, landfilter.rs y git_cmd.rs de jig) con los topes de esta instalación.
// Las frases de Dice son trozos de los mensajes de jig, para reconocerlos.
func uploadTroubles(t uploadTopes) []uploadTrouble {
	big := fmt.Sprintf("%dM", t.ArchivoMB)
	var out []uploadTrouble
	if t.DejaFuera {
		out = append(out, uploadTrouble{Que: fmt.Sprintf("Un archivo de más de %d MB, un binario compilado o node_modules, target y .venv", t.ArchivoMB),
			Dice:    "quedaron fuera",
			Arreglo: "No hace fallar la subida a un proyecto vacío: se queda fuera de cada confirmación y la orden lo nombra. Si la rechaza por el «tope por archivo», es uno enorme: quítalo de toda la historia con git filter-repo, que se instala aparte.",
			Orden:   "git filter-repo --strip-blobs-bigger-than " + big})
	} else {
		out = append(out, uploadTrouble{Que: fmt.Sprintf("Un archivo de más de %d MB, un binario compilado o node_modules, target y .venv", t.ArchivoMB),
			Dice:    "el tope es",
			Arreglo: "Se rechaza entera. Quítalo de toda la historia, no solo de la última confirmación, con git filter-repo, que se instala aparte.",
			Orden:   "git filter-repo --strip-blobs-bigger-than " + big})
	}
	if t.Archivos > 0 {
		out = append(out, uploadTrouble{Que: "Más de " + topeCifra(t.Archivos) + " archivos en alguna confirmación",
			Dice:    "un proyecto no admite más",
			Arreglo: "Quita de la historia las carpetas que sobren o repártelo en varios proyectos. Los de ahora se cuentan con git ls-files | wc -l.",
			Orden:   "git filter-repo --invert-paths --path CARPETA"})
	}
	if t.SubidaMB > 0 {
		out = append(out, uploadTrouble{Que: fmt.Sprintf("La historia empaquetada pasa de %d MB", t.SubidaMB),
			Dice:    "el máximo por subida es",
			Arreglo: "Quita lo grande de la historia, o sube una rama sin historia y añade --branch limpia a la orden.",
			Orden:   `git checkout --orphan limpia && git commit -m inicio`})
	}
	n := topeCifra(t.Confirmaciones)
	parts := fmt.Sprintf("git branch parte $(git rev-list --first-parent --reverse HEAD | sed -n %dp)", t.Confirmaciones)
	if t.DejaFuera {
		out = append(out, uploadTrouble{Que: "Más de " + n + " confirmaciones nuevas en un proyecto que ya tiene historia",
			Dice:    "entran como mucho",
			Arreglo: "La primera subida a un proyecto vacío no tiene este tope. Después, sube primero una parte con --branch parte y luego tu rama, que manda solo lo que falta.",
			Orden:   parts})
	} else {
		out = append(out, uploadTrouble{Que: "Más de " + n + " confirmaciones",
			Dice:    "entran como mucho",
			Arreglo: "Sube primero una parte con --branch parte y luego tu rama, que manda solo lo que falta.",
			Orden:   parts})
	}
	keys := "Bórralos de toda la historia y cambia las claves que llevaran: quitarlas no las vuelve secretas otra vez."
	if t.DejaFuera {
		keys = "Los que cubra tu .gitignore se quedan fuera sin fallar. Los demás: " + strings.ToLower(keys[:1]) + keys[1:]
	}
	return append(out,
		uploadTrouble{Que: "Un clon superficial", Dice: "es un clon superficial",
			Arreglo: "Trae su historia entera y repite.", Orden: "git fetch --unshallow"},
		uploadTrouble{Que: "Archivos de claves: .env, *.pem, *.key, *.p12, *.pfx, *.keystore, id_rsa, id_ed25519, id_ecdsa, .npmrc, .netrc, .pgpass o .aws/credentials",
			Dice: "blocked by security rules", Arreglo: keys, Orden: "git filter-repo --invert-paths --path ARCHIVO"},
		uploadTrouble{Que: "El proyecto ya no está vacío", Dice: "no es un avance directo del tronco",
			Arreglo: "Crea otro proyecto marcando «Voy a subir un repositorio que ya tengo», o trae lo que hay en este como dice el mensaje, combínalo y repite."},
		uploadTrouble{Que: "Tu máquina no tiene permiso", Dice: "el token no tiene el alcance",
			Arreglo: "Entra otra vez con jig login y, al conectar la máquina, incluye este proyecto. Para subir hace falta ser contribuidor o más."},
		uploadTrouble{Que: "Algo pide la aprobación de una persona", Dice: "pide la aprobación de una persona",
			Arreglo: "Sácalo de la historia y entra ese cambio después con jig land."},
		uploadTrouble{Que: "No cabe en el espacio que queda", Dice: "el contenido descomprimido pasa de",
			Arreglo: "Haz sitio en Ajustes, Espacio, o quita lo grande de la historia."},
		uploadTrouble{Que: "Repetiste la misma subida rechazada", Dice: "ya se rechazó hace poco",
			Arreglo: "Cambia lo que subes: tal cual, se rechaza de entrada durante un rato."},
	)
}
