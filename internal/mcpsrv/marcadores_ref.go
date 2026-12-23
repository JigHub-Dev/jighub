package mcpsrv

// Donde va un @N al leer y comparar vale también un marcador, como en la API y en `jh`.

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// refArg lee el valor: un número, «@35» o el nombre de un marcador («verde», «v1.0»). "" es sin él (nada o 0).
func refArg(v any) (string, error) {
	s := ""
	switch x := v.(type) {
	case nil:
	case string:
		s = strings.TrimPrefix(strings.TrimSpace(x), "@")
	case float64:
		if x < 0 || x != math.Trunc(x) {
			return "", errRef
		}
		s = strconv.FormatFloat(x, 'f', 0, 64)
	case int:
		s = strconv.Itoa(x)
	case uint64:
		s = strconv.FormatUint(x, 10)
	default:
		return "", errRef
	}
	if s == "0" {
		return "", nil
	}
	return s, nil
}

var errRef = errors.New("va un número de cambio (35 o «@35») o el nombre de un marcador («verde», «v1.0»)")
