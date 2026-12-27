package analysis

// Por qué se descarta un resultado: la categoría (además del texto) y el descarte de varios a la vez.

import (
	"errors"
	"slices"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	CauseFalsePositive = "false_positive"
	CauseWontFix       = "wont_fix"
	CauseTests         = "used_in_tests"
	CauseRisk          = "accepted_risk"
	CauseOther         = "other"

	// MaxBatch es cuántos resultados se descartan de una vez.
	MaxBatch = 100
)

// Causes son las categorías en el orden en que se ofrecen.
var Causes = []string{CauseFalsePositive, CauseWontFix, CauseTests, CauseRisk, CauseOther}

var (
	ErrCause = errors.New("la categoría del descarte es false_positive, wont_fix, used_in_tests, accepted_risk u other") // idioma: no
	ErrBatch = errors.New("marca entre 1 y 100 resultados")                                                              // idioma: no
)

// CauseName es la categoría como se lee.
func CauseName(code string) idioma.Texto {
	switch code {
	case CauseFalsePositive:
		return textos.CodigoAnalisisFalsoPositivo
	case CauseWontFix:
		return textos.CodigoAnalisisNoSeArregla
	case CauseTests:
		return textos.CodigoAnalisisSoloPruebas
	case CauseRisk:
		return textos.CodigoAnalisisRiesgoAceptado
	}
	return textos.CodigoAnalisisOtroMotivo
}

// cause da la categoría pedida; sin ninguna es «other».
func cause(code string) (string, error) {
	if code == "" {
		return CauseOther, nil
	}
	if !slices.Contains(Causes, code) {
		return "", ErrCause
	}
	return code, nil
}
