package vbase

import (
	"jighub/internal/community"
	"strconv"
)

func LinkNums() []int {
	out := make([]int, community.MaxProfileLinks)
	for i := range out {
		out[i] = i
	}
	return out
}

func LinkID(kind string, i int) string { return "enlace-" + kind + "-" + strconv.Itoa(i+1) }

func LinkLabelText(i int) string { return "Etiqueta del enlace " + strconv.Itoa(i+1) }

func LinkURLText(i int) string { return "Dirección del enlace " + strconv.Itoa(i+1) }
