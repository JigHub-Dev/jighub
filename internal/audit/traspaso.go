package audit

// Traspasar un proyecto a otra dueña (accounts/traspaso.go).
const (
	ProjectTransferred    = "project.transferred"         // en la organización de origen y en la de destino
	ProjectTransferNotice = "account.project.transferred" // a cada dueña de las dos; de ahí sale su aviso
	// Traspaso con aceptación (accounts/traspaso_peticiones.go).
	ProjectTransferRequested = "project.transfer.requested"         // en la organización de origen
	ProjectTransferCancelled = "project.transfer.request_cancelled" // en la de origen
	ProjectTransferRejected  = "project.transfer.request_rejected"  // en las dos
)
