package api

// Las rutas que abren una propuesta no abren dos veces lo mismo (internal/proposals/repetida.go). Aquí está lo que eso añade
// a sus respuestas en el documento OpenAPI.

type repeatKind int

const (
	repeatNone repeatKind = iota
	// repeatOK: la creación contesta 201 y la repetida, 200 con la propuesta.
	repeatOK
	// repeatCreated: la repetida contesta el mismo 201, con `already_open` junto a `proposal`.
	repeatCreated
)

var repeatable = map[string]repeatKind{
	"POST " + projectGroup + "/proposals":                  repeatOK,
	"POST " + projectGroup + "/proposals/{number}/revert":  repeatOK,
	"POST " + projectGroup + "/commits":                    repeatCreated,
	"POST " + projectGroup + "/move":                       repeatCreated,
	"POST " + projectGroup + "/restore":                    repeatCreated,
	"POST " + projectGroup + "/replace":                    repeatCreated,
	"PUT " + projectGroup + "/changes/{tx}/format-only":    repeatCreated,
	"DELETE " + projectGroup + "/changes/{tx}/format-only": repeatCreated,
}

// repeatResponses añade a resps lo de una ruta repetible. ok es su respuesta de éxito.
func repeatResponses(kind repeatKind, ok, resps map[string]any, errContent any) {
	switch kind {
	case repeatNone:
		return
	case repeatOK:
		resps["200"] = map[string]any{"description": "Ya estaba abierta con esos cambios: es la misma, con `already_open: true`, y no se creó otra.", "content": ok["content"]}
	case repeatCreated:
		ok["description"] = "Correcto. Con `already_open: true`, la propuesta de `proposal` ya estaba abierta con esto y no se abrió otra."
	}
	resps["409"] = map[string]any{"description": "`proposal_exists`: ya tienes una abierta del mismo origen y lo que mandas es distinto; " +
		"`error.details.number` dice cuál y no se guardó nada. Otros choques llevan su propio `error.code`.", "content": errContent}
}
