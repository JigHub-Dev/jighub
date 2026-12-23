package audit

// Acciones sobre los fragmentos sueltos. El recurso es su identificador interno, nunca su dirección; el detalle no lleva texto.
const (
	SnippetCreated        = "snippet.create"
	SnippetUpdated        = "snippet.update"
	SnippetDeleted        = "snippet.delete"
	SnippetTrashed        = "snippet.trash" // a la papelera: se puede recuperar
	SnippetRestored       = "snippet.restore"
	SnippetVersionDeleted = "snippet.version_delete"
	SnippetCommentDeleted = "snippet.comment_delete" // borrar el comentario de otra persona
	SnippetHidden         = "snippet.hide"
	SnippetShown          = "snippet.show"
	SnippetPrivateRead    = "snippet.admin_read" // la administración leyó un privado ajeno, por una denuncia
)
