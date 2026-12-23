package audit

// Perfil propio y sus listas, por la API, MCP o jh.
const (
	ProfileUpdated     = "profile.update"
	ProfileListCreated = "profile.list.create"
	ProfileListUpdated = "profile.list.update"
	ProfileListDeleted = "profile.list.delete"
	// OrgPageUpdated: un dueño cambió la descripción o los enlaces de la página de su organización.
	OrgPageUpdated = "org.page.update"
	// OrgMemberListing: un miembro decidió si sale en la página de la organización.
	OrgMemberListing = "org.member.listing"
)
