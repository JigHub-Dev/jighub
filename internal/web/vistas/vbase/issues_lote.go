package vbase

// BulkRejection es un issue que el lote no pudo tocar y por qué.
type BulkRejection struct {
	Number int
	Why    string
}

// BulkReportVM es el resultado del último lote de relaciones, listo para pintar.
type BulkReportVM struct {
	Action   string // «Cerrar como resuelto», «Padre #7»…
	Applied  []int
	Same     []int
	Rejected []BulkRejection
	Relation bool // padre o bloqueado por: a los rechazados se les puede elegir otro destino
	// ClosedToo: en Same también hay cerrados (mover de columna y poner en la cola no los tocan).
	ClosedToo bool
}
