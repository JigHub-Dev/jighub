package vbase

// IssueToDiscVM es lo de la ficha de un issue sobre su discusión.
type IssueToDiscVM struct {
	Number  int     // discusión en la que se convirtió; 0 si no
	Href    string  // vacío si quien mira no puede abrirla
	CanUndo bool    // ofrecer «Deshacer la conversión»
	Cats    []CatVM // categorías a las que se puede convertir; vacío: no se ofrece
}
