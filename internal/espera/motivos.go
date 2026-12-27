package espera

// Por qué terminaron las esperas que no son de una propuesta, una llevada, una versión o un marcador (esas tienen las suyas en
// su archivo). Es «wait.reason» en el --json de «jh esperar» y «reason=» en wait_for.
const (
	MotivoComprobado        = "checks_passed"
	MotivoAprobado          = "approved"
	MotivoReparos           = "concerns_open"
	MotivoRespondida        = "answered"
	MotivoSinRespuesta      = "question_closed"
	MotivoPuedeEntrar       = "can_land"
	MotivoNoSeArregla       = "waiting_wont_help"
	MotivoRutaCambiada      = "path_changed"
	MotivoVerde             = "green"
	MotivoRevertido         = "reverted"
	MotivoSinVerificador    = "no_verifier"
	MotivoEntro             = "landed"
	MotivoRechazado         = "rejected"
	MotivoNoExiste          = "not_found"
	MotivoSinEntrar         = "closed_without_landing"
	MotivoTareaLibre        = "task_available"
	MotivoResuelto          = "resolved"
	MotivoSinHacer          = "closed_unresolved"
	MotivoDuplicado         = "duplicate"
	MotivoTransferido       = "transferred"
	MotivoAgotado           = "attempts_exhausted"
	MotivoPlanAvanzo        = "plan_advanced"
	MotivoPlanHecho         = "plan_done"
	MotivoSinPlan           = "no_plan"
	MotivoPlanParado        = "plan_stuck"
	MotivoEjecucionBien     = "run_ok"
	MotivoEjecucionMal      = "run_failed"
	MotivoDespliegueListo   = "deployment_ready"
	MotivoDesplegado        = "deployment_done"
	MotivoDespliegueEnCurso = "already_running"
	MotivoDespliegueHecho   = "already_done"
	MotivoDespliegueMal     = "deployment_failed"
	MotivoEvento            = "event"
	MotivoExportada         = "export_ready"
	MotivoExportacionMal    = "export_failed"
	MotivoImportada         = "import_done"
	MotivoImportacionMal    = "import_failed"
	MotivoArchivado         = "project_archived"
)

// Archivado es la respuesta de una espera de algo que en un proyecto archivado ya no puede pasar: no entra ni se escribe nada.
func Archivado() Resultado {
	return Resultado{Imposible: "el proyecto está archivado: ahí no entra ni se escribe nada hasta que alguien lo reabra.", Motivo: MotivoArchivado} // idioma: no
}
