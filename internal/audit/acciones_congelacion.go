package audit

// Ventanas de congelación (internal/congelacion).
const (
	FreezeCreated = "project.freeze.created" // se puso una ventana, con su tronco, sus fechas, su motivo y quién puede saltársela
	FreezeEnded   = "project.freeze.ended"   // se quitó antes de acabar
	FreezePass    = "project.freeze.pass"    // alguien de la excepción abrió un pase, con su motivo
	FreezeEntered = "project.freeze.entered" // entró algo con un pase mientras la ventana regía
	FreezeBlocked = "project.freeze.blocked" // la ventana frenó una entrada o un pase
	FreezeSkipped = "project.freeze.skipped" // entró un cambio en principal con la ventana en vigor (saltadas.go)
	// Los pases que se piden (peticiones.go); aprobarlo es un FreezePass.
	FreezePassRequested = "project.freeze.pass_requested"
	FreezePassRejected  = "project.freeze.pass_rejected"
)
