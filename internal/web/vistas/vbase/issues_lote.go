package vbase

// BulkRejection es un issue que el lote no pudo tocar y por qué.
type BulkRejection struct {
	Number int
	Why    string
}

// BulkReportVM es el resultado del último lote de relaciones, listo para pintar.
type BulkReportVM struct {
	Action   string // «Padre #7» o «Bloqueado por #7»
	Applied  []int
	Same     []int
	Rejected []BulkRejection
}
