package vbase

// CitationVM es el dato de la página.
type CitationVM struct {
	Page
	Ref    ProjectRef
	Path   string
	Text   string
	BibTeX string
	Error  string
}
