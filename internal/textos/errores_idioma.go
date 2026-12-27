package textos

// Los errores de la API (y de lo que /mcp le pide) se escriben en español. Quien tiene la cuenta en inglés, o pide inglés con
// Accept-Language, los lee en inglés: MensajeAPI los reconoce con la misma forma que los avisos guardados (avisos_guardados.go).

import (
	"cmp"
	"slices"
	"strings"
	"sync"

	"jighub/internal/idioma"
)

// apiFrases son todos los errores que se saben decir en los dos idiomas. Son muchos: los que no llevan datos se buscan de una
// vez; los demás, por su forma, de la más larga a la más corta para que gane la más precisa.
var apiFrases = slices.Concat(erroresDeLaAPI(), erroresDeLaAPIMas(), erroresDeMCP(), erroresDeLasCapas(), erroresQueAnadeMCP(), erroresQueFaltaban(), erroresDeRoles())

var apiFijos = sync.OnceValue(func() map[string]string {
	out := make(map[string]string, len(apiFrases))
	for _, f := range apiFrases {
		if es := f.En(idioma.ES); !strings.Contains(es, "%") {
			out[es] = f.En(idioma.EN)
		}
	}
	return out
})

var apiFormas = sync.OnceValue(func() []avisoLeida {
	list := slices.Clone(apiFrases)
	slices.SortStableFunc(list, func(a, b avisoFrase) int { return cmp.Compare(len(b.En(idioma.ES)), len(a.En(idioma.ES))) })
	out := make([]avisoLeida, len(list))
	for i, f := range list {
		out[i] = avisoLeer(f, idioma.ES)
	}
	return out
})

// apiFijo es s en inglés si es un mensaje sin datos, lleve o no su punto final.
func apiFijo(s string) (string, bool) {
	if out, ok := apiFijos()[s]; ok {
		return out, true
	}
	out, ok := apiFijos()[s+"."]
	return strings.TrimSuffix(out, "."), ok
}

// ErrorAPIFalloNuestro es lo que se dice en inglés de un fallo del servidor que no tiene traducción propia.
var ErrorAPIFalloNuestro = t("Something failed on jighub’s side. Try again; if it keeps happening, give the request id to whoever runs this installation.",
	"Algo falló en jighub. Vuelve a intentarlo; si sigue pasando, dale el identificador de la petición a quien administra esta instalación.")

// MensajeAPI es msg, el mensaje en español de un error con ese estado HTTP, en el idioma l. ok es false si hay que dejar msg.
func MensajeAPI(l idioma.Lengua, status int, msg string) (out string, ok bool) {
	if l != idioma.EN {
		return msg, false
	}
	if out, ok = apiFijos()[msg]; ok {
		return out, true
	}
	// Lo declarado tal cual va antes que una forma con datos, que se lo podría tragar a medias.
	fijos, _ := registro()
	if out, ok = fijos[msg]; ok {
		return out, true
	}
	if out, ok = avisoEntero(apiFormas(), idioma.EN, msg); ok {
		return out, true
	}
	if out, ok = apiPorFrases(msg); ok {
		return out, true
	}
	if status >= 500 {
		return ErrorAPIFalloNuestro.En(idioma.EN), true
	}
	return msg, false
}

// Los errores de las páginas que no son HTML: imágenes, mapa del sitio y archivos fijos.
var (
	ErrorWebNoInstalacion = t("We couldn’t check the installation.", "No pudimos comprobar la instalación.")
	ErrorWebNoMapa        = t("We couldn’t build the sitemap.", "No pudimos armar el mapa del sitio.")
	ErrorWebNoProyecto    = t("We couldn’t read the project.", "No pudimos leer el proyecto.")
	ErrorWebNoPerfil      = t("We couldn’t read that profile.", "No pudimos leer ese perfil.")
	ErrorWebNoOrg         = t("We couldn’t read the organization.", "No pudimos leer la organización.")
	ErrorWebNoTarjeta     = t("We couldn’t draw the card.", "No pudimos dibujar la tarjeta.")
	ErrorWebOtrasImagenes = t("Other images are being processed. Try again in a moment.", "Hay otras imágenes en proceso. Vuelve a intentarlo en un momento.")
	ErrorWebMetodo        = t("Method not allowed.", "Método no permitido.")
	ErrorWebTokenNoVale   = t("The token is not valid, expired or was revoked.", "El token no es válido, venció o se revocó.")
	ErrorWebPrivada       = t("This installation is private: send a token in Authorization: Bearer.", "Esta instalación es privada: manda un token en Authorization: Bearer.")
	ErrorWebIdioma        = t("Unknown language", "Idioma desconocido")
	ErrorWebIdiomaDetalle = t("Choose English or Español.", "Elige English o Español.")
)

func erroresDeLaAPI() []avisoFrase {
	p := avisoES
	return []avisoFrase{
		p("Use Authorization: Bearer <token>.", "Usa Authorization: Bearer <token>."),
		p("Tokens go in the Authorization header, never in the address.", "Los tokens van en la cabecera Authorization, nunca en la dirección."),
		p("This route needs a token: send it in “Authorization: Bearer <token>” (with “jh”, “jh entrar”).", "Esta ruta necesita un token: mándalo en «Authorization: Bearer <token>» (con «jh», «jh entrar»)."),
		p("The token is not valid, expired or was revoked.", "El token no es válido, venció o se revocó."),
		p("Ask for a new one: a person creates it in %s (with “jh”, “jh entrar” again); an agent asks whoever is responsible for it, who creates it in %s (or, if an organization is responsible, in its Agents).", "Pide uno nuevo: una persona lo crea en %s (con «jh», «jh entrar» otra vez); un agente se lo pide a quien responde por él, que lo crea en %s (o, si responde una organización, en sus Agentes)."),
		p("If the account is disabled (or, for an agent, whoever is responsible for it no longer has access), a new token is not enough: whoever runs this installation has to sort it out.", "Si la cuenta está desactivada (o, en un agente, quien responde por él ya no tiene acceso), un token nuevo no basta: lo resuelve quien administra esta instalación."),
		p("This agent is paused. Whoever is responsible for it lifts the pause on the web; no new token is needed. Don’t retry: stop and tell whoever started you.", "Este agente está en pausa. La quita quien responde por él, en la web; no hace falta un token nuevo. No reintentes: para y dilo a quien te lanzó."),
		p("Too many invalid tokens from your address (the limit is %d per minute); wait %s.", "Demasiados tokens no válidos desde tu dirección (el máximo es %d por minuto); espera %s."),
		p("You went over the limit of %d requests per minute without a token from your address. With a token the limit is higher.", "Pasaste el límite de %d peticiones por minuto sin token desde tu dirección. Con un token el límite es mayor."),
		p("You went over the limit of %d requests per minute for this token or agent; the others on the account have their own. Whoever runs this installation can raise it.", "Pasaste el límite de %d peticiones por minuto de este token o agente; los demás de la cuenta tienen el suyo. Lo puede subir la administración de esta instalación."),
		p("Your account went over the %d requests per minute that your tokens and your agents’ add up to. Whoever runs this installation can raise that ceiling.", "Tu cuenta pasó las %d peticiones por minuto que suman tus tokens y los de tus agentes. Ese techo lo puede subir la administración de esta instalación."),
		p("You went over the limit of %d requests per minute to /mcp, counting your agents’. Whoever runs this installation can raise it.", "Pasaste el límite de %d peticiones por minuto a /mcp, contando las de tus agentes. Ese tope lo puede subir la administración de esta instalación."),
		p("Wait %d s.", "Espera %d s."),
		p("That method doesn’t exist on this route. It accepts: %s.", "Ese método no existe en esta ruta. Admite: %s."),
		p("That API route doesn’t exist. The ones there are listed in /api/v1/openapi.json.", "Esa ruta de la API no existe. Las que hay están en /api/v1/openapi.json."),
		p("This project has the %s section turned off.", "Este proyecto tiene apagada la sección %s."),
		p("That organization doesn’t exist or you don’t have access.", "No existe esa organización o no tienes acceso."),
		p("That project doesn’t exist or you don’t have access.", "No existe ese proyecto o no tienes acceso."),
		p("That project doesn’t exist in the organization or you don’t have access.", "No existe ese proyecto en la organización o no tienes acceso."),
		p("You are not a member of that organization.", "No eres miembro de esa organización."),
		p("This feature is not available.", "Esta función no está disponible."),
		p("This installation doesn’t offer this operation through the API.", "Esta instalación no ofrece esta operación por la API."),
		p("The cursor is not valid: ask for the list from the start.", "El cursor no es válido: pide la lista desde el principio."),
		p("The cursor is not valid: ask for the events from the start.", "El cursor no es válido: pide los eventos desde el principio."),
		p("The list changed since you started reading it: ask for it from the start.", "La lista cambió desde que empezaste a leerla: pídela desde el principio."),
		p("Send the body with Content-Type: application/json.", "Envía el cuerpo con Content-Type: application/json."),
		p("Send the file as the body, with Content-Type: application/zip.", "Envía el archivo como cuerpo, con Content-Type: application/zip."),
		p("The body was arriving too slowly. Send it again.", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo."),
		p("The file didn’t arrive complete. Send it again.", "El archivo no llegó entero. Vuelve a enviarlo."),
		p("The file didn’t arrive complete or was arriving too slowly. Send it again.", "El archivo no llegó entero o llegaba demasiado despacio. Vuelve a enviarlo."),
		p("The request took too long.", "La petición tardó demasiado."),
		p("There are too many searches at once. Try again in a few seconds.", "Hay demasiadas búsquedas a la vez. Vuelve a intentarlo en unos segundos."),
		p("path is missing (the path of a file).", "Falta path (la ruta de un archivo)."),
		p("path is missing: the path of a file.", "Falta path: la ruta de un archivo."),
		p("`enabled` is missing.", "Falta `enabled`."),
		p("name must be an identifier: letters, digits and underscore.", "name debe ser un identificador: letras, dígitos y guion bajo."),
		p("days goes from 1 to 366; or since and until are YYYY-MM-DD dates with at most 366 days between them.", "days va de 1 a 366; o since y until son fechas AAAA-MM-DD con como mucho 366 días entre ellas."),
		p("content_base64 is not valid base64.", "content_base64 no es base64 válido."),
		p("change is a change number (12 or @12).", "change es un número de cambio (12 o @12)."),
		p("Pass from and to as change numbers, with from lower than to.", "Pasa from y to como números de cambio, con from menor que to."),
		p("q takes up to 300 characters.", "q admite hasta 300 caracteres."),
		p("proposal is the number of a proposal.", "proposal es el número de una propuesta."),
		p("project is written organization/project.", "project se escribe organización/proyecto."),
		p("Give change or proposal, just one.", "Di change o proposal, uno solo."),
		p("Idempotency-Key takes up to %d characters.", "Idempotency-Key admite hasta %d caracteres."),
		p("That change doesn’t exist.", "No existe ese cambio."),
		p("There is no such change.", "No hay ese cambio."),
		p("That @N is not in the project’s index.", "Ese @N no está en el índice del proyecto."),
		p("That file doesn’t exist at this @N.", "Ese archivo no existe en este @N."),
		p("That discussion doesn’t exist.", "No existe esa discusión."),
		p("That issue doesn’t exist.", "No existe ese issue."),
		p("That proposal doesn’t exist.", "No existe esa propuesta."),
		p("That milestone doesn’t exist.", "No existe ese hito."),
		p("That image doesn’t exist.", "No existe esa imagen."),
		p("That incident doesn’t exist.", "No existe ese incidente."),
		p("That version doesn’t exist.", "No existe esa versión."),
		p("That reference doesn’t exist.", "No existe esa referencia."),
		p("That label doesn’t exist in the project.", "No existe esa etiqueta en el proyecto."),
		p("That window doesn’t exist.", "No existe esa ventana."),
		p("That checkbox doesn’t exist.", "No existe esa casilla."),
		p("That approval doesn’t exist.", "No existe esa aprobación."),
		p("That batch doesn’t exist.", "No existe ese lote."),
		p("That finding doesn’t exist.", "No existe ese hallazgo."),
		p("That team doesn’t exist.", "No existe ese equipo."),
		p("That link doesn’t exist.", "No existe ese enlace."),
		p("That agent doesn’t exist or you are not responsible for it.", "No existe ese agente o no respondes por él."),
		p("That collection doesn’t exist.", "No existe esa colección."),
		p("That category doesn’t exist.", "No existe esa categoría."),
		p("That doesn’t exist.", "No existe eso."),
		p("There is no trunk with that name.", "No hay un tronco con ese nombre."),
		p("There is nothing noted with that identifier.", "No hay nada apuntado con ese identificador."),
		p("You don’t have that notification.", "No tienes ese aviso."),
		p("You are not following that.", "No sigues eso."),
		p("The proposal deletes that file.", "La propuesta borra ese archivo."),
		p("A hidden discussion can’t be pinned.", "Una discusión oculta no se puede fijar."),
		p("Notifications are for people: an agent reads events through the API.", "Los avisos son de personas: un agente consume eventos por la API."),
		p("The language of that file is not understood yet.", "Todavía no se entiende el lenguaje de ese archivo."),
	}
}
