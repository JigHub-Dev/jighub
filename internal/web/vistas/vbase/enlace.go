package vbase

// JigLinkVM es la página del enlace de un proyecto con jig.
type JigLinkVM struct {
	Page         Page
	Ref          ProjectRef
	JigName      string // el nombre en jig por el que se pregunta
	Held         bool   // en duda; si no, desligado
	CanRelink    bool   // solo la administración de la instalación
	Same         bool   // jig tiene ahora el mismo proyecto de la fila: se puede volver a enlazar
	Seen         int64  // el proyecto de jig sobre el que se decide; 0 si no hay
	CreatedInJig string
	Registered   string
	Unread       bool // jig no contestó: Seen a 0 no dice que no haya proyecto
}
