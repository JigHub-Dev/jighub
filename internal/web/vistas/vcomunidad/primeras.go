package vcomunidad

import (
	"jighub/internal/conv"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// FirstPostsVM es la página «En espera».
type FirstPostsVM struct {
	vbase.Page
	Base      string
	Moderator bool
	Waiting   []HeldRow
	Done      []HeldRow
}

// HeldRow es un texto de la cola.
type HeldRow struct {
	ID, Author, Where, Subject, Title, Body, State, Note, DecidedBy string
	At                                                              time.Time
	// Changes son los archivos de una propuesta en espera.
	Changes []conv.HeldChange
}

// heldChangeLabel dice de un vistazo qué hace la propuesta con un archivo.
func heldChangeLabel(c conv.HeldChange) string {
	switch c.Op {
	case "add":
		return "Nuevo: " + c.Path
	case "delete":
		return "Borra: " + c.Path
	case "rename":
		return "Renombra: " + c.OldPath + " a " + c.Path
	}
	return "Cambia: " + c.Path
}

// heldOffLabel y heldOnLabel son los botones del proyecto: con la organización puesta, lo suyo solo cuenta si ella la quita.
func heldOffLabel(org bool) string {
	if org {
		return "Quitar también la del proyecto"
	}
	return "Dejar de retener"
}

func heldOnLabel(org bool) string {
	if org {
		return "Retener aunque la organización la quite"
	}
	return "Retener primeras contribuciones"
}
