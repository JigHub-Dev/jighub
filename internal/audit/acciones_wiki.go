package audit

// Wiki del proyecto (internal/wiki). Guardar una página no se audita: queda en su historia, con quién y por qué.
const (
	// WikiPageDelete: se borró una página (su texto queda en Ajustes → Borrado hasta que se elimine).
	WikiPageDelete = "wiki.page.delete"
	// WikiPageRestore: se restauró una página borrada.
	WikiPageRestore = "wiki.page.restore"
	// WikiImageDelete: se borró de verdad una imagen de la wiki.
	WikiImageDelete = "wiki.image.delete"
	// WikiSettings: se cambió quién puede editar la wiki.
	WikiSettings = "wiki.settings"
)
