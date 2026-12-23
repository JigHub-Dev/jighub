package vbase

// PropDesde es el aviso: la propuesta cambió desde la versión K.
type PropDesde struct {
	K     int
	Sight bool // K sale del diff que se le pintó en este navegador, no de un comentario suyo
	Gone  bool // la copia de la versión K ya no está: no hay comparación
}

// PropCompara es la pestaña Archivos con solo lo que cambió desde la versión From.
type PropCompara struct {
	From             int
	Why              string // por qué no se puede comparar
	Same             bool   // las dos versiones dejan los archivos igual
	BaseFrom, BaseTo uint64 // distintos: la comparación puede traer cambios del tronco
}
