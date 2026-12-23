package vrevision

import (
	"strconv"
)

func approvalsText(n int) string {
	if n == 1 {
		return "Visto bueno"
	}
	return strconv.Itoa(n) + " vistos buenos"
}
