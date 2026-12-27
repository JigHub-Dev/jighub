package textos

// Lo que /mcp añade por su cuenta a un error: cómo seguir tras un fallo, el dato que no vale y la explicación de unos
// argumentos que no casan con el esquema de la herramienta.

import "jighub/internal/idioma"

// ErrorDeMCP es msg, un error escrito en español por /mcp, en el idioma l; lo que no reconoce queda como está.
func ErrorDeMCP(l idioma.Lengua, msg string) string {
	out, _ := MensajeAPI(l, 0, msg)
	return out
}

// Lo que /mcp escribe alrededor del mensaje de la API.
var (
	MCPContesto = idioma.Nuevo1[string]("jighub answered %s.", "jighub contestó %s.")
	MCPEspera   = idioma.Nuevo1[int]("Wait %d s.", "Espera %d s.")
	MCPPeticion = idioma.Nuevo1[string]("(request %s)", "(petición %s)")
)

// La explicación de unos argumentos que no valen.
var (
	MCPArgNoValidos   = idioma.Nuevo1[string]("Invalid arguments for %s", "Argumentos de %s no válidos")
	MCPArgTipo        = plantilla("%s: “%s” has to be %s and %s arrived.", "%s: «%s» tiene que ser %s y llegó %s.")
	MCPArgFalta       = idioma.Nuevo1[string]("missing “%s”", "falta «%s»")
	MCPArgNoExiste    = idioma.Nuevo1[string]("“%s” doesn’t exist", "«%s» no existe")
	MCPArgEs          = idioma.Nuevo1[string]("it is “%s”", "es «%s»")
	MCPArgVaDentro    = idioma.Nuevo1[string]("it goes inside each element of “%s”", "va dentro de cada elemento de «%s»")
	MCPArgQuiza       = idioma.Nuevo1[string]("%s?", "¿%s?")
	MCPArgO           = t(" or ", " o ")
	MCPArgEn          = idioma.Nuevo1[string](" (in “%s”)", " (en «%s»)")
	MCPArgCadaUno     = idioma.Nuevo1[string]("each element of %s", "cada elemento de %s")
	MCPArgAcepta      = idioma.Nuevo1[string]("Accepted by %s:", "Acepta %s:")
	MCPArgObligatorio = t(" required ", " obligatorio ")
	MCPArgOpcional    = t(" Optional ", " Opcional ")
	MCPTipoTexto      = t("a text", "un texto")
	MCPTipoEntero     = t("a whole number", "un número entero")
	MCPTipoNumero     = t("a number", "un número")
	MCPTipoSiNo       = t("true or false", "true o false")
	MCPTipoLista      = t("a list", "una lista")
	MCPTipoObjeto     = t("an object", "un objeto")
)

func erroresQueAnadeMCP() []avisoFrase {
	p := avisoES
	return []avisoFrase{
		p("It may have been applied.", "Puede que sí se haya aplicado."),
		p("Nothing was applied.", "No se aplicó nada."),
		p("Before repeating it, check whether it was done: blindly it may end up twice.", "Antes de repetirlo, comprueba si se hizo: a ciegas puede quedar dos veces."),
		p("It is safe to repeat it.", "Es seguro repetirlo."),
		p("It is safe to repeat it after %d s.", "Es seguro repetirlo pasados %d s."),
		p("It is safe to repeat it with the same idempotency key (%s).", "Es seguro repetirlo con la misma clave de idempotencia (%s)."),
		p("It is safe to repeat it with the same idempotency key (%s) after %d s.", "Es seguro repetirlo con la misma clave de idempotencia (%s) pasados %d s."),
		p("Field: %s (accepts: %s).", "Campo: %s (admite: %s)."),
		p("Field: %s.", "Campo: %s."),
		p("minimum %d", "mínimo %d"),
		p("maximum %d", "máximo %d"),
		p("minimum %d; maximum %d", "mínimo %d; máximo %d"),
	}
}
