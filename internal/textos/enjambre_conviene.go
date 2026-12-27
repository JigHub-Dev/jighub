package textos

import "jighub/internal/idioma"

// «Qué agente conviene», en la página del enjambre.
var (
	EnjambreConvieneTitulo     = t("Which agent suits", "Qué agente conviene")
	EnjambreConvieneResumen    = t("Declared spend and what lasted, per agent", "Gasto declarado y lo que quedó, por agente")
	EnjambreConvieneQueEs      = idioma.Nuevo1[int]("Changes agents landed on the main trunk in the last %d days. For you to look and decide.", "Cambios que los agentes entraron en el tronco principal en los últimos %d días. Para mirar y decidir.")
	EnjambreConvieneNadie      = idioma.Nuevo1[int]("No agent has landed a change or declared spend in the last %d days.", "Ningún agente ha entrado un cambio ni declarado gasto en los últimos %d días.")
	EnjambreConvieneNoLeido    = t("This could not be read right now.", "Ahora mismo no se pudo leer.")
	EnjambreConvieneCambios    = t("Changes", "Cambios")
	EnjambreConvieneGasto      = t("Declared spend", "Gasto declarado")
	EnjambreConvieneTokens     = idioma.Nuevo1[string]("%s tokens", "%s tokens")
	EnjambreConvieneSinGasto   = t("none declared", "nada declarado")
	EnjambreConvieneSemana     = t("Standing after 7 days", "En pie a los 7 días")
	EnjambreConvieneMes        = t("Standing after 30 days", "En pie a los 30 días")
	EnjambreConvienePorCambio  = t("Spend per change still there at 30 days", "Gasto por cambio en pie a los 30 días")
	EnjambreConvienePocos      = t("Too little data", "Pocos datos")
	EnjambreConvieneDe         = idioma.Nuevo2[string, string]("%s of %s changes", "%s de %s cambios")
	EnjambreConvieneConEdad    = idioma.NuevoPlural("%s change that old", "%s changes that old", "%s cambio con esa antigüedad", "%s cambios con esa antigüedad")
	EnjambreConvieneSinEdad    = t("No change that old yet", "Aún ningún cambio con esa antigüedad")
	EnjambreConvieneNotaPie    = t("A change is standing if it had not been reverted by then.", "Un cambio sigue en pie si para entonces no se había revertido.")
	EnjambreConvieneNotaPocos  = idioma.Nuevo1[int]("With fewer than %d changes a percentage says little, so none is shown.", "Con menos de %d cambios un porcentaje dice poco: no se enseña.")
	EnjambreConvieneNotaGasto  = t("Spend is what each agent declared; it can be incomplete. The spend per change counts only changes 30 days old or older that have declared spend, and is not shown when there are few.", "El gasto es lo que declaró cada agente; puede faltar. El gasto por cambio cuenta solo los cambios de 30 días o más con gasto declarado, y con pocos no se enseña.")
	EnjambreConvieneDeclarados = idioma.NuevoPlural("from %s change with declared spend", "from %s changes with declared spend", "de %s cambio con gasto declarado", "de %s cambios con gasto declarado")
	EnjambreConvieneNinguno    = t("None still there", "Ninguno sigue en pie")
	EnjambreConvieneRecorte    = t("There were more changes than can be counted here: only the newest are in.", "Hubo más cambios de los que caben en esta cuenta: entran los más nuevos.")
	EnjambreConvieneOrden      = t("Rows are in alphabetical order. This is not a ranking.", "Las filas van en orden alfabético. No es una clasificación.")
)
