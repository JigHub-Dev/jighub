package audit

// Roles propios de una organización (docs/diseno/roles-propios.md). Darlos o quitarlos se apunta como cualquier acceso
// (project.role.set), con el nombre del rol propio.
const (
	OrgRoleCreated = "org.role.created"
	OrgRoleUpdated = "org.role.updated"
	OrgRoleDeleted = "org.role.deleted"
)
