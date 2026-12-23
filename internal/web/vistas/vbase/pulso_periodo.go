package vbase

import (
	"jighub/internal/community"
	"time"
)

// PeriodVM es la pantalla «Resumen del periodo».
type PeriodVM struct {
	Page         Page
	Ref          ProjectRef
	Days         int // 7, 30 o 90; 0 con fechas
	Since, Until string
	Problem      string
	Data         community.Period
}

var periodRanges = []int{7, 30, 90}

func periodSpan(p community.Period) string {
	return "Del " + p.From.Format(time.DateOnly) + " al " + p.To.Add(-time.Second).Format(time.DateOnly) + " (UTC)."
}

func closeReasonLabel(k string) string {
	switch k {
	case "resolved":
		return "resuelto"
	case "not_planned":
		return "no se hará"
	case "duplicate":
		return "duplicado"
	}
	return ""
}
