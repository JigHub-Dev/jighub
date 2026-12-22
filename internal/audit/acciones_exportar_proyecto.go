package audit

// Exportar un proyecto entero (internal/projectexport). ResourceID es el proyecto.
const (
	ProjectExportRequested  = "project.export.requested"
	ProjectExportReady      = "project.export.ready"
	ProjectExportFailed     = "project.export.failed"
	ProjectExportDownloaded = "project.export.downloaded"
)
