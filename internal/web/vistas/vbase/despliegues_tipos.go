package vbase

import (
	"strconv"
	"strings"
)

func EnvCount(n int64, one, many string) string {
	if n == 1 {
		return one
	}
	return strings.Replace(many, "%d", strconv.FormatInt(n, 10), 1)
}
