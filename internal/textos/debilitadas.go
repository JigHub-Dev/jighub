package textos

import "jighub/internal/idioma"

// El aviso de pruebas debilitadas, en la página de un cambio y en la de su pedido.
var (
	DebilTitulo  = t("Weakened tests", "Pruebas debilitadas")
	DebilBorrada = t("is gone", "ya no está")
	DebilSaltada = t("is now skipped", "ahora se salta")
	DebilMenos   = idioma.Nuevo2[int, int]("checks less: %d → %d", "comprueba menos: %d → %d")
	DebilCasos   = idioma.Nuevo2[int, int]("runs fewer cases: %d → %d", "prueba menos casos: %d → %d")
	DebilSola    = t("runs alone: the others in its file no longer run", "corre sola: las demás de su archivo dejan de correr")
	DebilNuevas  = idioma.NuevoPlural("It also adds %s test.", "It also adds %s tests.",
		"También añade %s prueba.", "También añade %s pruebas.")
	DebilMas   = idioma.Nuevo1[int]("And %d more.", "Y %d más.")
	DebilAviso = t("A warning only: it blocks nothing. Found by fixed rules that may miss or misread something.",
		"Es solo un aviso: no bloquea nada. Sale de reglas fijas, que pueden no ver algo o leerlo mal.")
)
