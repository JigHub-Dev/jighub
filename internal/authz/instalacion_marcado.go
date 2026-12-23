package authz

// InstanceManage: administrar la instalación con un token (leer y cambiar /api/v1/instance, y con él jh y MCP). Antes bastaban
// user.read y user.notifications, que casi cualquier token de quien administra ya llevaba para otra cosa: es permiso aparte,
// que se marca, y ningún token anterior lo tiene. Solo sirve a la persona que administra la instalación, nunca a un agente. La
// web no lo mira: allí es InstanceRead con la sesión.
const InstanceManage Action = "instance.manage"

func init() {
	TerminalOnly, TokenMarked = append(TerminalOnly, InstanceManage), append(TokenMarked, InstanceManage)
}
