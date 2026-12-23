package audit

// Un dueño levanta a mano la marca de baja SCIM de un correo (accounts/scim_levantar.go).
const (
	ScimMarkLifted = "scim.mark.lifted"    // en la organización
	ScimMarkNotice = "account.scim.lifted" // a cada uno de los demás dueños; de ahí sale su aviso
)
