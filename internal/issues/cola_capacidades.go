package issues

import (
	"errors"
	"slices"
	"strings"

	"jighub/internal/nombres"
)

// Capacidades de la cola (docs/diseno/COLA-DE-AGENTES.md): la persona que pone un issue puede decir qué pide saber («go», «css»)
// y el agente dice al pedir qué sabe. Es reparto, no un permiso: lo declarado no se comprueba ni abre nada que el token no abra.

const (
	QueueNeedsMax = 10 // capacidades que pide un issue
	QueueCanMax   = 30 // capacidades que declara un agente al pedir
)

var (
	ErrQueueSkill = errors.New("una capacidad es una palabra de hasta 30 letras o números (admite + # . _ -): hasta 10 por issue y 30 por agente")
	ErrQueueMax   = errors.New("el tope que declaras no puede pasar del tope por agente del proyecto")

	skillName = nombres.Nueva(`^[\p{Ll}\p{Lo}\p{N}][\p{Ll}\p{Lo}\p{N}+#._-]*$`, 30)
)

// ParseSkills deja las capacidades en minúsculas, sin repetir y en orden; vale hasta max. Nunca devuelve nil sin error.
func ParseSkills(list []string, max int) ([]string, error) {
	out := []string{}
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			continue
		}
		if !skillName.MatchString(v) {
			return nil, ErrQueueSkill
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	if len(out) > max {
		return nil, ErrQueueSkill
	}
	slices.Sort(out)
	return out, nil
}

// SplitSkills parte lo que se escribe en un campo: separadas por comas o espacios. Nunca devuelve nil.
func SplitSkills(s string) []string {
	return append([]string{}, strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })...)
}
