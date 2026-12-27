package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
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

func periodSpan(ctx context.Context, p community.Period) string {
	return textos.ComunidadGenteDelAl.T(ctx, p.From.Format(time.DateOnly), p.To.Add(-time.Second).Format(time.DateOnly))
}

func closeReasonLabel(ctx context.Context, k string) string {
	switch k {
	case "resolved":
		return textos.ComunidadGenteResuelto.T(ctx)
	case "not_planned":
		return textos.ComunidadGenteNoSeHara.T(ctx)
	case "duplicate":
		return textos.ComunidadGenteDuplicado.T(ctx)
	}
	return ""
}
