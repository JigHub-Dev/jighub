package vbase

import (
	"strings"
)

// shellQuote deja un texto ajeno (un nombre de archivo) como una sola palabra del shell.
func shellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }
