package textos

import "jighub/internal/idioma"

// «Qué se intentó y no funcionó» (internal/intentos). Los motivos que van dentro son de quien los escribió y no se traducen.
var (
	IntentosRevertido   = idioma.Nuevo3[string, string, string]("Undone in %s by %s: %s", "Revertido en %s por %s: %s")
	IntentosDespues     = idioma.Nuevo1[string]("Landed afterwards: %s", "Después entró: %s")
	IntentosCerrada     = t("Closed without merging.", "Se cerró sin unir.")
	IntentosSustituida  = t("Closed without merging: another one replaced it.", "Se cerró sin unir: la sustituyó otra.")
	IntentosAbandonada  = t("Closed without merging after a long time without activity.", "Se cerró sin unir tras mucho tiempo sin movimiento.")
	IntentosRetirada    = t("Its author closed it without merging.", "La cerró su autor sin unirla.")
	IntentosPideCambios = idioma.Nuevo2[string, string]("@%s asked for changes: %s", "@%s pidió cambios: %s")
	IntentosSenalado    = idioma.Nuevo1[string]("The checker points at this change and did not undo it: %s", "El verificador señala este cambio y no lo revirtió: %s")
)
