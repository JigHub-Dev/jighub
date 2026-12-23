package vbase

import (
	"strings"
)

func PluralPersonas(n int) string {
	if n == 1 {
		return "persona está"
	}
	return "personas están"
}

func Capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
