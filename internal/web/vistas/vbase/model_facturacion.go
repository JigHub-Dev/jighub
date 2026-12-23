package vbase

import (
	"strconv"
)

// miles escribe un entero con punto como separador de miles («10.240»).
func Miles(n int) string {
	s := strconv.Itoa(n)
	if n < 0 {
		return "-" + Miles(-n)
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}
