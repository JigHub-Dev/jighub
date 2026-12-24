package jigd

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
)

// Plain dice, para quien usa la web, qué pasó y qué puede hacer cuando jig contesta un error o no contesta. El mensaje de jig
// habla de alcances, sockets y operaciones: va al registro del servidor, no a la pantalla. Las excepciones son la salida de la
// comprobación del proyecto y por qué no vale un jig.toml: lo que necesita quien escribió el cambio para arreglarlo.
func Plain(err error) string {
	if err == nil {
		return ""
	}
	slog.Warn("jig devolvió un error", "error", err)
	var own interface{ UserMessage() string } // una negativa de jighub que ya viene escrita para la persona (tope.MemoryError)
	if errors.As(err, &own) {
		return own.UserMessage()
	}
	if MaybeDone(err) {
		return "Se cortó la conexión con el proyecto y no sabemos si llegó a hacerse. Compruébalo antes de repetirlo."
	}
	if errors.Is(err, ErrUnavailable) {
		return "El proyecto no responde ahora mismo. Prueba otra vez en unos minutos."
	}
	var je *Error
	if !errors.As(err, &je) {
		return plainFailed
	}
	if je.Limited {
		return "Hay demasiadas peticiones a la vez y no se pudo completar. Espera un momento y prueba otra vez."
	}
	switch je.Code {
	case "Forbidden", "Unauthorized":
		return "No tienes permiso para hacer esto en este proyecto. Pídeselo a quien lo administra."
	case "Conflict":
		return "Otro cambio entró antes y no se pueden unir solos. Vuelve a abrirlo y repite tu cambio."
	case CodeSecretHeld:
		return je.Message
	case CodeClobber:
		return "No entró nada: el cambio quita casi todo lo que había en un archivo que ya existía. Revisa que de verdad quieres reemplazarlo."
	case "CheckFailed":
		return "La comprobación del proyecto falló con este cambio, así que no entró. Esto es lo que dijo: " + je.Message
	case "Busy":
		return "El proyecto está ocupado con otros cambios. Espera unos segundos y prueba otra vez."
	case "BlockedPath":
		var d struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(je.Details, &d) == nil && d.Reason == "scan" {
			return "No entró nada: lo frenan las reglas [scan] de jig.toml."
		}
		return "No entró nada: jig no deja guardar archivos de claves o contraseñas (.env, claves privadas, certificados, .npmrc y parecidos). Quítalo o usa otro nombre; un ejemplo sin valores puede llamarse .env.example."
	case "CaseCollision":
		return "Ese nombre de archivo o carpeta no se puede usar en este proyecto. Elige otro."
	case "InvalidArgument":
		// De un jig.toml mal escrito jig da la línea y el motivo, que es lo que necesita quien lo escribió para arreglarlo.
		if i := strings.Index(je.Message, "el cambio a jig.toml no se acepta"); i >= 0 {
			return "No entró nada: " + je.Message[i:]
		}
		return "El proyecto no aceptó esos datos. Revísalos y prueba otra vez."
	case "NotFound", "Gone":
		return "Eso ya no está en el proyecto. Recarga la página."
	case "Closed":
		return "Esto ya está cerrado y no admite más cambios."
	case "TrunkLimit":
		return "El proyecto ya tiene demasiadas propuestas abiertas a la vez. Cierra o une alguna y prueba otra vez."
	case "QuotaExceeded":
		if TooManyProjects(err) {
			return TooManyProjectsMessage
		}
		if QueueFull(err) {
			return "La cola de tareas está llena. Prueba otra vez más tarde."
		}
		return "No queda espacio en el proyecto. Borra lo que no uses o pide más a quien administra esta instalación."
	case "Unsupported", CodeOutdated:
		return "Esta instalación todavía no puede hacer esto. Avisa a quien la administra."
	}
	return plainFailed
}

const plainFailed = "Algo falló y no se hizo nada. Prueba otra vez; si se repite, avisa a quien administra esta instalación."
