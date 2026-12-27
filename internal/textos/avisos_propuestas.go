package textos

import "jighub/internal/idioma"

// Los avisos de una propuesta, en el idioma de quien los recibe (internal/proposals/avisos.go). proposals/purga.go reconoce
// «@quien propone: título» en los dos.
var (
	RevisionAvisoPropone   = idioma.Nuevo2[string, string]("@%s proposes: %s", "@%s propone: %s")
	RevisionAvisoRespondio = idioma.Nuevo3[string, int32, string]("@%s replied on #%d %s", "@%s respondió en #%d %s")
	RevisionAvisoResumen   = idioma.NuevoPlural("%s file", "%s files", "%s archivo", "%s archivos")
	RevisionAvisoUnio      = idioma.Nuevo1[uint64]("merged your proposal as @%d", "unió tu propuesta como @%d")
	RevisionAvisoCerro     = t("closed your proposal", "cerró tu propuesta")
	RevisionAvisoCerroSpam = t("closed your proposal as spam", "cerró como spam tu propuesta")
	// Lo que le pasa a una encadenada o a la que depende de otra.
	RevisionAvisoCambioDebajo     = t("changed the proposal below yours", "cambió la propuesta que está debajo de la tuya")
	RevisionAvisoCerroDebajo      = t("closed the proposal below yours", "cerró la propuesta que está debajo de la tuya")
	RevisionAvisoCerroDependencia = t("closed without merging a proposal yours depends on", "cerró sin unir una propuesta de la que depende la tuya")
	RevisionAvisoUnioDependencia  = t("merged a proposal yours depended on", "unió una propuesta de la que dependía la tuya")
	RevisionAvisoAbajoCambio      = t("changed", "cambió")
	RevisionAvisoAbajoEntro       = t("landed", "entró")
)
