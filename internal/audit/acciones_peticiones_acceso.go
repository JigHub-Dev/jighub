package audit

// Pedir acceso a un proyecto; aceptar es un project.role.set con «por_peticion».
const (
	ProjectAccessRequested = "project.access.requested"
	ProjectAccessWithdrawn = "project.access.withdrawn"
	ProjectAccessRejected  = "project.access.rejected"
)
