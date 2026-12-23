package notify

// KindRelease y KindMarker: una versión nueva o un marcador movido que alguien pidió que le avisaran (internal/relwatch). Van
// directos a la bandeja, sin evento: la versión ya sale por su webhook.
const (
	KindRelease Kind = "version-nueva"
	KindMarker  Kind = "marcador-movido"
	// KindPath: cambió un archivo o una carpeta que alguien sigue (internal/pathwatch).
	KindPath Kind = "ruta-cambiada"
	// KindSearch: apareció algo nuevo para una búsqueda de código guardada (internal/searchwatch).
	KindSearch Kind = "busqueda-nueva"
)
