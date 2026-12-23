package audit

// InstanceAccountsRead: quien administra la instalación sacó la lista de cuentas y con qué entra cada una.
const InstanceAccountsRead = "instance.accounts.export"

// AccessReportExported: alguien descargó el informe «Quién puede qué».
const AccessReportExported = "access.report.exported"

// Revisión periódica de accesos: se retiró algo de una vez (lo que se quitó va además en la línea de cada camino) o se
// encendió o apagó el recordatorio.
const (
	AccessReviewApplied  = "access.review.applied"
	AccessReminderToggle = "access.review.reminder"
)
