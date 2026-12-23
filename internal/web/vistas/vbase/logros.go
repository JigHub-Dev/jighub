package vbase

import (
	"time"
)

// LogroVM es una insignia para mostrar.
type LogroVM struct {
	Key    string
	Name   string
	Detail string
	Rule   string
	Since  time.Time
}
