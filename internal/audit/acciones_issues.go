package audit

// Acciones de issues que cruzan proyectos.
const (
	// IssueTransferred registra la transferencia de un issue a otro proyecto de la misma organización. ResourceID es
	// `org/proyecto#N` del origen; el detalle lleva el destino.
	IssueTransferred = "issue.transferred"
	// DiscussionTransferred registra el traslado de una discusión. ResourceID es `id del proyecto de origen:N`, como en las demás
	// acciones de discusiones; el detalle lleva el destino.
	DiscussionTransferred = "discussion.transferred"
	// ChangeMarkRefused: entró un cambio con la marca de una unión que no es el suyo, y no cerró nada. ResourceID es
	// `org/proyecto@N`; el detalle lleva la propuesta, el agente de jig y por qué.
	ChangeMarkRefused = "change.mark.refused"
)

// Exportar los issues de un proyecto a un archivo (internal/issueexport). ResourceID es el proyecto.
const (
	IssueExportRequested  = "issues.export.requested"
	IssueExportReady      = "issues.export.ready"
	IssueExportFailed     = "issues.export.failed"
	IssueExportDownloaded = "issues.export.downloaded"
)

// Importar el archivo de issues de otra instalación (internal/issueload). ResourceID es el proyecto.
const (
	IssueLoadUploaded  = "issues.load.uploaded"
	IssueLoadConfirmed = "issues.load.confirmed"
	IssueLoadDone      = "issues.load.done"
	IssueLoadFailed    = "issues.load.failed"
	IssueLoadDiscarded = "issues.load.discarded"
	// IssueLoadLinked: una cuenta confirmó que un nombre del origen es ella. IssueLoadUnlinked lo deshace.
	IssueLoadLinked   = "issues.load.linked"
	IssueLoadUnlinked = "issues.load.unlinked"
)
