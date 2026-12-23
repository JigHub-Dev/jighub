package vbase

// EditAccess dice qué botones de edición se pintan en la vista de un archivo o de una carpeta.
type EditAccess struct {
	Show       bool   // hay algo que pintar
	Editable   bool   // se mira la punta: los botones llevan al editor
	EditHref   string // vacío si el archivo no es de texto editable
	MoveHref   string // renombrar o mover (archivo o carpeta)
	DeleteHref string
	CopyHref   string // duplicar (archivo o carpeta)
	ModeHref   string // permiso de ejecución (solo un archivo)
	CreateHref string // en una carpeta
	UploadHref string // «Subir archivos», en una carpeta (code_subir.go)
	MultiHref  string // «Cambiar varios», en una carpeta y en un archivo (code_varios.go)
	PatchHref  string // «Aplicar parche», en una carpeta (code_parche.go)
	FolderHref string // «Nueva carpeta», en una carpeta
	TipHref    string // en un @N antiguo: la misma página en la punta
	// RestoreHref: en un @N antiguo de un archivo (no un enlace ni uno demasiado grande) o de una carpeta, dejarlo como estaba (code_restaurar.go).
	RestoreHref string
	Folder      bool // lo que se restaura es una carpeta
	Closed      bool // editar está cerrado para quien mira (cerrado.go): en vez de botones va la frase
	Proposes    bool // quien mira no puede entrar al tronco: guardar crea una propuesta
	ReceiveOnly bool // proyecto enlazado (solo_recibe.go): en vez de botones va la frase
}
