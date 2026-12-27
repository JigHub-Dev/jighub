package textos

// La primera cuenta de la instalación pide un código que sale en el registro del servidor (internal/arranque).
var (
	RegistroCodigo       = t("Setup code", "Código de instalación")
	RegistroCodigoAyuda  = t("It is in the server log, in the line with the sign-up address. Also: jighub admin codigo-registro", "Está en el registro del servidor, en la línea con la dirección de alta. También: jighub admin codigo-registro")
	RegistroCodigoNoVale = t("That setup code isn’t valid. Copy it from the server log, or run jighub admin codigo-registro.", "Ese código de instalación no vale. Cópialo del registro del servidor, o ejecuta jighub admin codigo-registro.")
)
