package authz

// OrgOutsideRemove: quitar a un colaborador externo un acceso, o todos, por la API, jh o MCP; en la web es lo que ya pide
// gestionar miembros. Solo quita: dar acceso o subir un rol sigue pidiendo a la persona en la web.
const OrgOutsideRemove Action = "org.outside.remove"

func init() {
	orgMin[OrgOutsideRemove] = orgMin[OrgMembersManage]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgOutsideRemove), append(TokenMarked, OrgOutsideRemove)
}
