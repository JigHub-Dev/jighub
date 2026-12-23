package authz

// UserNotifySettings: cambiar por la API, jh o MCP qué avisos llegan por correo y qué agentes se silencian. Decide cuánto se
// entera una persona de lo que pasa, así que solo lo hace ella: un agente no, lleve lo que lleve. Es de TokenMarked. No toca
// la dirección de correo, y los avisos de seguridad no se apagan.
const UserNotifySettings Action = "user.notification_settings"

func init() {
	TerminalOnly, TokenMarked = append(TerminalOnly, UserNotifySettings), append(TokenMarked, UserNotifySettings)
}
