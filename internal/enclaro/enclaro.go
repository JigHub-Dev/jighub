// Package enclaro dice en español los códigos del servidor en la salida para personas (jh y las frases de MCP). En los
// argumentos, con --json y en la API los códigos no cambian.
package enclaro

import (
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Codigos es cada estado o resultado y sus dos formas: «un issue abierto», «una propuesta abierta».
var Codigos = map[string][2]string{
	"accepted": {"aceptado", "aceptada"}, "active": {"activo", "activa"}, "answered": {"contestado", "contestada"},
	"approve": {"visto bueno", "visto bueno"}, "approved": {"aprobado", "aprobada"}, "at_risk": {"en riesgo", "en riesgo"}, // idioma: no
	"awaiting_key": {"esperando la clave", "esperando la clave"}, "canceled": {"cancelado", "cancelada"}, // idioma: no
	"cancelled": {"cancelado", "cancelada"}, "check": {"probando", "probando"},
	"check_failed": {"falló la comprobación", "falló la comprobación"}, "checked": {"comprobado", "comprobada"}, // idioma: no
	"cloning": {"clonando", "clonando"}, "closed": {"cerrado", "cerrada"}, "comment": {"solo comentario", "solo comentario"},
	"complete": {"completo", "completa"}, "completed": {"terminado", "terminada"}, "concern": {"con reparo", "con reparo"}, // idioma: no
	"confirmed": {"confirmado", "confirmada"}, "conflict": {"chocó", "chocó"}, "delivered": {"entregado", "entregada"}, // idioma: no
	"denied": {"denegado", "denegada"}, "doing": {"en curso", "en curso"}, "done": {"terminado", "terminada"}, // idioma: no
	"draft": {"borrador", "borrador"}, "duplicate": {"duplicado", "duplicada"}, "empty": {"sin cambios", "sin cambios"}, // idioma: no
	"en_curso": {"en curso", "en curso"}, "entered": {"entró", "entró"}, "error": {"error", "error"}, // idioma: no
	"expired": {"caducado", "caducada"}, "fail": {"falla", "falla"}, "failed": {"fallido", "fallida"},
	"failure": {"falló", "falló"}, "false_positive": {"falso positivo", "falso positivo"}, "green": {"verde", "verde"}, // idioma: no
	"held": {"retenido", "retenida"}, "importing": {"importando", "importando"}, "in_progress": {"en curso", "en curso"}, // idioma: no
	"inactive": {"inactivo", "inactiva"}, "info": {"informativo", "informativa"}, "lost": {"perdido", "perdida"},
	"merge": {"uniendo", "uniendo"}, "merged": {"unido", "unida"}, "muted": {"silenciado", "silenciada"},
	"muted_all": {"silenciado del todo", "silenciada del todo"}, "not_planned": {"descartado", "descartada"}, // idioma: no
	"off_track": {"desviado", "desviada"}, "ok": {"bien", "bien"}, "on_track": {"al día", "al día"}, // idioma: no
	"open": {"abierto", "abierta"}, "outdated": {"desactualizado", "desactualizada"}, "paused": {"en pausa", "en pausa"}, // idioma: no
	"pending": {"pendiente", "pendiente"}, "proposed": {"propuesto", "propuesta"}, "published": {"publicado", "publicada"}, "queued": {"en cola", "en cola"}, // idioma: no
	"ready": {"listo", "lista"}, "red": {"rojo", "roja"}, "redeemed": {"canjeado", "canjeada"},
	"refused": {"rechazado", "rechazada"}, "registering": {"registrando", "registrando"},
	"rejected": {"rechazado", "rechazada"}, "reopened": {"reabierto", "reabierta"},
	"request_changes": {"pide cambios", "pide cambios"}, "resolved": {"resuelto", "resuelta"},
	"reverted": {"revertido", "revertida"}, "review": {"en revisión", "en revisión"}, "revoked": {"revocado", "revocada"}, // idioma: no
	"rotated": {"rotado", "rotada"}, "running": {"en marcha", "en marcha"}, // idioma: no
	"sin_novedades": {"sin novedades", "sin novedades"}, "skipped": {"omitido", "omitida"}, // idioma: no
	"subscribed": {"siguiendo", "siguiendo"}, "succeeded": {"bien", "bien"}, "success": {"bien", "bien"},
	"suspect": {"sospechoso", "sospechosa"}, "todo": {"por hacer", "por hacer"}, "unverified": {"sin verificar", "sin verificar"}, // idioma: no
	"uploaded": {"subido", "subida"}, "waiting": {"esperando", "esperando"}, "withdrawn": {"retirado", "retirada"},
	"blocked": {"bloqueado", "bloqueada"}, "dismissed": {"descartado", "descartada"}, "fixed": {"arreglado", "arreglada"},
	"landed": {"entrado", "entrada"}, "missing": {"falta", "falta"}, "pass": {"pasa", "pasa"},
	"sin_dato": {"sin dato", "sin dato"}, "warn": {"aviso", "aviso"}, // idioma: no
	"reject": {"rechazado", "rechazada"}, "skip": {"saltado", "saltada"}, "expire": {"caducado", "caducada"},
	"supersede": {"reemplazado", "reemplazada"}, "available": {"disponible", "disponible"},
	"discarded": {"descartado", "descartada"}, "retryable": {"por reintentar", "por reintentar"}, // idioma: no
	"scheduled": {"programado", "programada"}, "sending": {"enviando", "enviando"},
	"failing": {"fallando", "fallando"}, "off": {"apagado", "apagada"}, "sin-revisar": {"sin revisar", "sin revisar"}, // idioma: no
	"con-reparos": {"con reparos", "con reparos"}, "reparos-resueltos": {"reparos resueltos", "reparos resueltos"}, // idioma: no
	// Deshacer un pedido: el del deshacer y los de cada paso.
	"redone": {"rehecho", "rehecha"}, "trying": {"intentando", "intentando"}, "omitted": {"omitido", "omitida"}, // idioma: no
}

// M dice en masculino un código conocido; lo demás sale como llegó.
func M(codigo string) string {
	if t, ok := Codigos[codigo]; ok {
		return t[0]
	}
	return codigo
}

// F es M para lo femenino (propuesta, discusión, versión, tarea...).
func F(codigo string) string {
	if t, ok := Codigos[codigo]; ok {
		return t[1]
	}
	return codigo
}

var verificaciones = map[string]string{"green": "verificado", "pending": "sin verificar", "suspect": "bajo sospecha", // idioma: no
	"reverted": "revertido", "off": "sin verificador", "declared": "declarado, no comprobado aquí"} // idioma: no

// Verificacion dice en español el `verification` de «qué falta» de un cambio ya entrado.
func Verificacion(codigo string) string {
	if t, ok := verificaciones[codigo]; ok {
		return t
	}
	return codigo
}

// Rol es lo que enseña un listado de miembros o accesos: el valor que se escribe en las órdenes y, al lado, su nombre.
// Un rol propio u otro texto sale como llegó.
func Rol(codigo string) string {
	if r := authz.Role(codigo); r.Valid() {
		return codigo + " [" + r.Label() + "]"
	}
	return codigo
}

var visibilidades = map[string]string{"public": "público", "private": "privado", "internal": "interno"} // idioma: no

// AlHacerPublico es lo que se avisa al hacer público un proyecto, por todas las vías.
const AlHacerPublico = "Al hacerlo público se verá y se podrá descargar todo, historia incluida, sin excepciones." // idioma: no

// Visibilidad es como Rol: el valor que se escribe y su nombre.
func Visibilidad(codigo string) string {
	if t, ok := visibilidades[codigo]; ok {
		return codigo + " [" + t + "]"
	}
	return codigo
}

var avisos = map[string]string{
	"mention": "mención", "reply": "respuesta", "ref": "referencia", "review": "revisión", "review_request": "te piden revisar", // idioma: no
	"review_ok": "visto bueno", "assigned": "asignación", "closed": "cierre", "reopened": "reapertura", // idioma: no
	"unblocked": "desbloqueo",
	// Lo que pasa en una conversación que sigues (internal/conv/seguidores.go).
	"follow_comment": "comentario en lo que sigues", "follow_version": "versión nueva en lo que sigues", // idioma: no
	"follow_merged": "unión en lo que sigues", "follow_closed": "cierre en lo que sigues", // idioma: no
	"follow_approved": "visto bueno en lo que sigues", "follow_changes": "cambios pedidos en lo que sigues", // idioma: no
	"follow_discussion": "discusión nueva en lo que sigues", // idioma: no
}

// Aviso dice la clase de un aviso; las que no conoce salen como llegaron.
func Aviso(clase string) string {
	if t, ok := avisos[clase]; ok {
		return t
	}
	return clase
}

var causas = map[string]string{
	"false_positive": "falso positivo", "wont_fix": "no se arregla", "used_in_tests": "de pruebas", // idioma: no
	"accepted_risk": "riesgo aceptado", "other": "otro",
}

// Causa es por qué se descartó un resultado de análisis: el valor que se escribe y su nombre.
func Causa(codigo string) string {
	if t, ok := causas[codigo]; ok {
		return codigo + " [" + t + "]"
	}
	return codigo
}

// RazonDeSuscripcion dice por qué sigues una conversación.
func RazonDeSuscripcion(codigo string) string {
	switch codigo {
	case "manual":
		return "porque lo pediste" // idioma: no
	case "author":
		return "lo abriste" // idioma: no
	case "comment":
		return "comentaste"
	case "assigned":
		return "asignado a ti"
	case "mention":
		return "te mencionaron"
	}
	return codigo
}

// NadiePrueba dice por qué nadie está probando lo que entra en el tronco.
func NadiePrueba(codigo string) string {
	switch codigo {
	case "no_runner":
		return "no hay ningún runner conectado" // idioma: no
	case "no_matching_runner":
		return "ningún runner conectado tiene las etiquetas que pide el proyecto" // idioma: no
	}
	return codigo
}

// RazonDeIncidente dice en español por qué jig abrió el incidente (los mismos textos que da `jig verify`).
func RazonDeIncidente(codigo string) string { return RazonDeIncidenteTexto(codigo).En(idioma.ES) }

// RazonDeIncidenteTexto es RazonDeIncidente en los dos idiomas, para la web.
func RazonDeIncidenteTexto(codigo string) idioma.Texto {
	switch codigo {
	case "multiple_culprits":
		return textos.ProyectoBaseAIncVarios
	case "interaction":
		return textos.ProyectoBaseAIncInteraccion
	case "no_baseline":
		return textos.ProyectoBaseAIncSinVerde
	case "search_exhausted":
		return textos.ProyectoBaseAIncSinCorridas
	case "revert_not_clean":
		return textos.ProyectoBaseAIncChoca
	case "culprit_not_revertible":
		return textos.ProyectoBaseAIncNoRevertible
	case "unstable_failure":
		return textos.ProyectoBaseAIncNoSeRepite
	case "tip_moving":
		return textos.ProyectoBaseAIncTroncoRapido
	case "auto_revert_off":
		return textos.ProyectoBaseAIncSinAutoRevertir
	case "frozen":
		return textos.ProyectoBaseAIncCongelado
	case "tests_failed", "failed":
		return textos.ProyectoBaseAIncPruebas
	}
	return textos.ProyectoBaseAIncSinSenal
}
