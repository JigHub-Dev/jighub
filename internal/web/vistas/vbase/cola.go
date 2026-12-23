package vbase

// BatchRef es el lote de la cola en que entró un cambio, si sigue entre los recientes de jigd.
type BatchRef struct {
	Size int
	Href string
}
