package tope

// Lleno es el «no» de un tope que se cuenta, con sus cifras: quien lo contesta las pone aparte además de en la frase. Envuelve al
// error de siempre, así que errors.Is sigue diciendo cuál es y RetryIn cuánto falta, si se libera solo.
type Lleno struct {
	Err   error
	Name  string // cuál es el tope
	Limit int64
	Used  int64  // 0: no se sabe o no se dice
	How   string // cómo se libera
}

func (l *Lleno) Error() string { return l.Err.Error() }
func (l *Lleno) Unwrap() error { return l.Err }
