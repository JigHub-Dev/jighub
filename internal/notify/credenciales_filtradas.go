package notify

// Avisos de secretos de jighub a la vista (internal/tokens/filtrado.go).

import "strings"

// credencialDe nombra una credencial según la clase que anota la auditoría (tokens.Cred*) y dice dónde se crea otra.
func credencialDe(detail map[string]any) (what, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	switch text("clase") {
	case "autorizacion":
		what, href = "la autorización", "/ajustes/sesiones"
	case "scim":
		what, href = "el token de SCIM", "/para-mirar"
	case "secreto_de_aplicacion":
		what, href = "el secreto de la aplicación", "/ajustes/aplicaciones"
	case "enlace":
		what, href = "un enlace de invitación", "/para-mirar"
	default:
		what, href = "el token", "/ajustes/tokens"
	}
	if name := strings.TrimSpace(text("nombre")); name != "" && text("clase") != "enlace" {
		what += " «" + name + "»"
	}
	if holder := text("titular"); holder != "" {
		what += " de @" + holder
	}
	return what, href
}

func exposedText(detail map[string]any) (title, body, href string) {
	what, _ := credencialDe(detail)
	body = what + " sigue valiendo y su secreto está escrito en jighub"
	if where, _ := detail["donde"].(string); where != "" {
		body += ": en " + where
	}
	return "Un secreto tuyo está a la vista", strings.ToUpper(body[:1]) + body[1:] + ". Anúlalo, crea otro y quítalo de donde se publicó.", "/ajustes/hallados"
}

func heldRevokedText(ip string, detail map[string]any) (title, body, href string) {
	what, href := credencialDe(detail)
	body = "Alguien presentó " + what + " y quedó sin valer. Para presentarlo hay que tener el secreto entero, así que se había visto."
	if ip != "" {
		body += " Se presentó desde " + ip + "."
	}
	return "Se anuló un secreto tuyo que estaba a la vista", body + " Crea uno nuevo si aún lo necesitas y quítalo de donde se publicó.", href
}
