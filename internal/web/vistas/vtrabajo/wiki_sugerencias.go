package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiSuggestionsVM struct {
	Page      vbase.Page
	Base      string
	Rows      []wiki.Suggestion
	Maintains bool
	Suggest   bool
}

type WikiSuggestVM struct {
	Page      vbase.Page
	Base      string
	Slug      string // vacía: página nueva
	PageTitle string
	Rev       int32
	Title     string
	Body      string
	Note      string
	Problem   string
	Preview   string
}

type WikiSuggestionVM struct {
	Page      vbase.Page
	Base      string
	S         wiki.Suggestion
	Maintains bool
	Lines     []vbase.DiffLine
	Added     int
	Removed   int
	HTML      string
}

// wikiSuggestionErasable dice si quien mira puede retirar la sugerencia o borrar su texto.
func wikiSuggestionErasable(vm WikiSuggestionVM) bool {
	switch vm.S.State {
	case wiki.SuggestionOpen:
		return vm.S.Mine
	case wiki.SuggestionRejected:
		return (vm.S.Mine || vm.Maintains) && (vm.S.Body != "" || vm.S.Withheld)
	}
	return false
}
