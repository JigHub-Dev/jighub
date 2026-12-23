package authz

// UserBlocks: ver, poner y quitar los bloqueos personales de la cuenta por la API, jh o MCP. Bloquear es cosa de una persona:
// un agente no puede, lleve lo que lleve. Es de TokenMarked: el token de una persona lo lleva solo si ella lo marca.
const UserBlocks Action = "user.blocks"

func init() {
	TerminalOnly, TokenMarked = append(TerminalOnly, UserBlocks), append(TokenMarked, UserBlocks)
}
