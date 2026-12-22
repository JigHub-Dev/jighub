package scim

import (
	"encoding/json"
	"fmt"
	"strings"
)

// parseFilter lee el subconjunto de `filter=` (RFC 7644 §3.4.2.2) que usan Okta y Entra: uno o más `atributo eq "valor"`
// unidos por `and`. Devuelve atributo (en minúsculas) → valor. Cualquier otra cosa (or, not, paréntesis, co, sw, gt…) es un
// error: nunca se ignora un filtro a medias, porque devolvería más resultados de los pedidos. allowed son los atributos
// que acepta el recurso.
func parseFilter(s string, allowed ...string) (map[string]string, error) {
	out := map[string]string{}
	rest := strings.TrimSpace(s)
	if rest == "" {
		return out, nil
	}
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for {
		var attr, op, val string
		var err error
		if attr, rest = word(rest); attr == "" {
			return nil, fmt.Errorf("falta el atributo del filtro")
		}
		attr = strings.ToLower(attr)
		if !ok[attr] {
			return nil, fmt.Errorf("el atributo «%s» no se puede filtrar (se admite: %s)", attr, strings.Join(allowed, ", "))
		}
		if op, rest = word(rest); !strings.EqualFold(op, "eq") {
			return nil, fmt.Errorf("el operador «%s» no está admitido: solo eq (y `and` entre varios)", op)
		}
		if val, rest, err = value(rest); err != nil {
			return nil, err
		}
		if _, dup := out[attr]; dup {
			return nil, fmt.Errorf("el atributo «%s» aparece dos veces en el filtro", attr)
		}
		out[attr] = val
		if rest == "" {
			return out, nil
		}
		var conj string
		if conj, rest = word(rest); !strings.EqualFold(conj, "and") {
			return nil, fmt.Errorf("«%s» no está admitido: solo se pueden unir condiciones con and", conj)
		}
		if rest == "" {
			return nil, fmt.Errorf("el filtro termina en and")
		}
	}
}

// word separa la primera palabra (hasta un espacio) y devuelve el resto sin espacios iniciales.
func word(s string) (string, string) {
	s = strings.TrimLeft(s, " \t")
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimLeft(s[i:], " \t")
}

// value lee el valor de una comparación: un texto entre comillas (con escapes JSON) o true, false y null sin ellas.
func value(s string) (string, string, error) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", "", fmt.Errorf("falta el valor del filtro")
	}
	if s[0] != '"' {
		w, rest := word(s)
		switch strings.ToLower(w) {
		case "true", "false", "null":
			return strings.ToLower(w), rest, nil
		}
		return "", "", fmt.Errorf("el valor del filtro va entre comillas dobles")
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			var v string
			if err := json.Unmarshal([]byte(s[:i+1]), &v); err != nil {
				return "", "", fmt.Errorf("el valor del filtro no es un texto válido")
			}
			return v, strings.TrimLeft(s[i+1:], " \t"), nil
		}
	}
	return "", "", fmt.Errorf("falta cerrar las comillas del valor del filtro")
}
