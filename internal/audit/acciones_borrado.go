package audit

// Eliminaciones de texto de la conversación (DECISIONES D25 y D28). El detalle nunca lleva el texto.
const (
	// ConversationVersionPurge: una persona eliminó una versión anterior de un texto o un título anterior de un issue o de una
	// propuesta. El detalle lleva el proyecto, el sujeto, el número de versión y los bytes.
	ConversationVersionPurge = "conversation.version_purge"
	// ConversationPurge: se eliminó de verdad un comentario borrado, a mano o por el trabajo de fondo (actor del sistema).
	// El detalle lleva su id, el sujeto, las filas vaciadas, los bytes, cuándo se borró y el motivo.
	ConversationPurge = "conversation.purge"
	// ConversationPurgeRequest: una persona pidió eliminar un texto ajeno y falta la segunda (DECISIONES D111).
	ConversationPurgeRequest = "conversation.purge_request"
	// ConversationPurgeCancel: alguien que modera descartó una petición.
	ConversationPurgeCancel = "conversation.purge_cancel"
)
