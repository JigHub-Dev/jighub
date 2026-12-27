package textos

import "jighub/internal/idioma"

// Por qué no llegó una entrega de webhook y qué puede hacer quien la recibe (internal/webhooks/causas.go). El español es lo
// que se guarda con la entrega: cambiarlo deja sin traducir lo ya guardado.
var (
	WebhookCausaDireccion    = t("the address could not be used: the name does not exist or points to a network that is not allowed", "no se pudo usar la dirección: el nombre no existe o apunta a una red que no se permite")
	WebhookCausaPlazo        = t("no response in time (10 s)", "no respondió a tiempo (10 s)")
	WebhookCausaTLS          = t("the secure connection failed (certificate or TLS)", "falló la conexión segura (certificado o TLS)")
	WebhookCausaCertCaducado = t("the destination's certificate has expired or is not valid yet", "el certificado del destino está caducado o todavía no vale")
	WebhookCausaCertEmisor   = t("the destination's certificate is not trusted: it is self-signed or the intermediate chain is missing", "el certificado del destino no es de confianza: es autofirmado o falta la cadena intermedia")
	WebhookCausaCertNombre   = t("the destination's certificate is for a different host name", "el certificado del destino es de otro nombre de máquina")
	WebhookCausaSinTLS       = t("the destination answers plain HTTP on an https address", "el destino contesta HTTP sin cifrar en una dirección https")
	WebhookCausaConexion     = t("could not connect to the destination", "no se pudo conectar con el destino")
	WebhookCausaCorte        = t("the connection was cut before the response arrived", "la conexión se cortó antes de recibir la respuesta")
	WebhookCausaOtra         = t("the request could not be completed", "no se pudo completar la petición")
	WebhookCausaPausado      = t("not sent: the webhook was paused or off", "el webhook estaba pausado")
	WebhookCausaColaLlena    = t("queue full: this webhook or its organization has too many pending deliveries", "cola llena: hay demasiadas entregas pendientes de este webhook o de su organización")
	WebhookCausaSinAcceso    = t("not sent: the account that caused it is set aside", "la cuenta que lo causó está apartada")
	WebhookCausaNombra       = t("not sent: it names an account that is set aside", "nombra una cuenta apartada")
	WebhookCausaRespondio    = idioma.Nuevo1[int]("it responded %d", "respondió %d")
	WebhookCausaTope         = idioma.Nuevo2[int, string]("the limit of %d deliveries a day was reached: you can redeliver from %s (UTC)", "se llegó al tope de %d entregas al día: se puede reenviar a partir del %s (UTC)")
	WebhookPausaFallos       = idioma.Nuevo1[int]("%d deliveries in a row failed.", "%d entregas seguidas fallaron.")
	WebhookPausaUltima       = idioma.Nuevo2[string, string]("%s The last one: %s.", "%s La última: %s.")

	WebhookPistaFirma      = idioma.Nuevo1[string]("If your receiver rejected the signature: use the whole secret (whsec_…, the one ending in %s), compute the HMAC over the raw body exactly as it arrives (its size is in Content-Length, among the headers sent) and accept any of the v1 values.", "Si tu receptor rechazó la firma: usa el secreto entero (whsec_…, el que termina en %s), calcula el HMAC sobre el cuerpo crudo tal como llega (su tamaño va en Content-Length, en las cabeceras enviadas) y acepta cualquiera de los valores v1.")
	WebhookPistaCredencial = t("The destination rejected the address or its token: check that it is still the current one.", "El destino rechazó la dirección o su token: comprueba que siga siendo el vigente.")
	WebhookPistaRuta       = t("Check the path of the address: nothing there accepts a POST.", "Revisa la ruta de la dirección: ahí no hay nada que acepte un POST.")
	WebhookPistaRedirige   = t("jighub does not follow redirects: set the final address.", "jighub no sigue redirecciones: pon la dirección final.")
	WebhookPistaYaNo       = t("A 410 says the destination no longer exists: fix the address and turn the webhook on.", "Un 410 dice que el destino ya no existe: corrige la dirección y enciende el webhook.")
	WebhookPistaCupo       = t("The destination is limiting requests.", "El destino está limitando las peticiones.")
	WebhookPistaFalloSuyo  = t("The error is in the receiver: look at its log for that time (the Jighub-Delivery header identifies this delivery).", "El error está en el receptor: mira su registro a esa hora (la cabecera Jighub-Delivery identifica esta entrega).")
	WebhookPistaPlazo      = t("Answer 2xx as soon as you receive it and do the work afterwards.", "Contesta 2xx en cuanto la recibas y haz el trabajo después.")
	WebhookPistaNombre     = t("Check that the host name resolves in public DNS; private and local addresses are not allowed.", "Comprueba que el nombre resuelva en el DNS público; las direcciones privadas y locales no se permiten.")
	WebhookPistaCert       = t("Serve the full certificate chain, in date and for that host name.", "Sirve la cadena completa del certificado, en fecha y para ese nombre.")
	WebhookPistaConexion   = t("Check that the server is up, listening on that port and lets the connection through its firewall.", "Comprueba que el servidor esté arriba, escuche en ese puerto y el cortafuegos deje pasar la conexión.")

	WebhookDocsFirma = t("The secret is used whole, with its whsec_ prefix. For 24 hours after rotating it the header carries two v1 values: accept any of them. Each attempt is signed with its own time. If it does not match, compare the number of bytes you read with the Content-Length among the headers sent, shown with each delivery: a body that was parsed and serialized again no longer matches.", "El secreto se usa entero, con su prefijo whsec_. Durante 24 horas tras rotarlo la cabecera lleva dos valores v1: vale cualquiera. Cada intento se firma con su hora. Si no cuadra, compara los bytes que leíste con el Content-Length de las cabeceras enviadas, que se ve en cada entrega: un cuerpo leído como JSON y vuelto a escribir ya no coincide.")

	WebhookWebEnCola           = t("Queued", "En cola")
	WebhookWebSiguiente        = idioma.Nuevo2[string, int]("Next attempt not before %s. Attempts left: %d.", "Siguiente intento no antes de %s. Intentos que quedan: %d.")
	WebhookWebNoSeReintenta    = t("It will not be retried: the webhook is off or paused.", "No se va a reintentar: el webhook está apagado o en pausa.")
	WebhookWebReenviarFallidas = t("Resend the failed ones (last 24 hours)", "Reenviar las fallidas (últimas 24 horas)")
	WebhookWebReenviadas       = idioma.Nuevo1[int]("Resent: %d.", "Reenviadas: %d.")
	WebhookWebQuedan           = idioma.Nuevo2[int, int]("Resent: %d. Left: %d; repeat in a minute.", "Reenviadas: %d. Quedan %d: repite dentro de un minuto.")
	WebhookWebSinFallidas      = t("There are no failed deliveries from the last 24 hours to resend.", "No hay entregas fallidas de las últimas 24 horas por reenviar.")
)
