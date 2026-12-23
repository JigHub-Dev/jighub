package releases

import (
	"regexp"
	"slices"
	"strings"
)

// breakingMotiveRE es la forma de declararlo en el propio motivo: «BREAKING CHANGE» o el «!» de `feat(api)!: …`.
var breakingMotiveRE = regexp.MustCompile(`BREAKING[ -]CHANGE|^[a-z]+(\([^)]*\))?!:`)

// Incompatible dice si un cambio está marcado como incompatible: por sus etiquetas (las mismas que suben el primer número de la
// versión siguiente) o porque su motivo lo declara.
func Incompatible(labels []string, motive string) bool {
	for _, l := range labels {
		if slices.Contains(majorLabels, strings.ToLower(l)) {
			return true
		}
	}
	return breakingMotiveRE.MatchString(motive)
}
