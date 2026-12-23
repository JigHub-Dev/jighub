package authz

// «Revisión de accesos» (internal/accounts/revision_accesos.go): ver lo que lleva tiempo sin usarse en la organización y
// retirarlo. Es de los dueños. Es de TokenMarked: un agente lo lleva solo si la persona lo marca y puede quien responde por
// él; con él quita cuentas sin uso y nada más (no da acceso a nadie ni toca a las dueñas).
const OrgAccessReview Action = "org.access.review"

func init() {
	orgMin[OrgAccessReview] = orgMin[OrgMembersManage]
	TerminalOnly = append(TerminalOnly, OrgAccessReview)
	TokenMarked = append(TokenMarked, OrgAccessReview)
}
