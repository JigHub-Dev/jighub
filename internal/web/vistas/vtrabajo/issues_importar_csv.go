package vtrabajo

import (
	"jighub/internal/issueimport"
	"jighub/internal/web/vistas/vbase"
)

// IssueCSVFormVM es el dato del formulario de subida.
type IssueCSVFormVM struct {
	vbase.Page
	Base string // /org/proyecto/issues
}

// IssueCSVPreviewVM es el dato de la elección de columnas y la vista previa.
type IssueCSVPreviewVM struct {
	vbase.Page
	Base    string
	ID      string
	File    *issueimport.CSVFile
	Map     issueimport.CSVMapping
	Preview issueimport.CSVPreview
	Problem string // por qué no hay vista previa
	// Types dice qué pasará con cada tipo del archivo en la organización del proyecto.
	Types []CSVTypeFate
	// People son los asignados del archivo, para emparejarlos; Refused, por qué no arrancó lo que se pidió.
	People  []CSVPersonPick
	Refused string
}

// CSVPersonPick es un asignado del archivo y lo que sale escrito en su campo: el handle del miembro que se llama igual, o lo
// que ya había tecleado quien importa.
type CSVPersonPick struct {
	issueimport.CSVPerson
	Handle string
}

// CSVTypeFate es un tipo del archivo: con qué tipo de aquí entra (vacío: no existe y esas filas entran sin tipo).
type CSVTypeFate struct {
	issueimport.CSVType
	Here string
}
