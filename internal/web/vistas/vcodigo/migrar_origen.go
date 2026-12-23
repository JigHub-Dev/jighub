package vcodigo

import (
	"jighub/internal/migrate"
	"slices"
)

// migrateTerms son los textos propios de un origen.
type MigrateTerms struct {
	Pulls       string // «pull requests» | «merge requests»
	RepoHint    string
	RepoExample string
	TokenHint   string
	ServerHint  string
}

// offersIssues dice si entre las piezas están los issues: sin ellos no se pregunta por los cerrados.
func offersIssues(pieces []PieceOpt) bool {
	return slices.ContainsFunc(pieces, func(p PieceOpt) bool { return p.Key == migrate.PieceIssues })
}
