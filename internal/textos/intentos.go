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
	IntentosDijo        = idioma.Nuevo2[string, string]("@%s said when closing it: %s", "@%s dijo al cerrarla: %s")
	IntentosSoltada     = idioma.Nuevo1[string]("Given back unfinished. Tried: %s", "Se soltó sin terminar. Se probó: %s")
	IntentosQuitada     = idioma.Nuevo1[string]("Taken back from whoever had it. Tried: %s", "Se le quitó a quien la tenía. Se probó: %s")
	IntentosCaducada    = idioma.Nuevo1[string]("Ran out of time unfinished. Tried: %s", "Caducó sin terminar. Se probó: %s")
	IntentosPorQue      = idioma.Nuevo1[string]("Why it didn’t work: %s", "Por qué no salió: %s")
)
