package vadmin

import (
	"context"
	"time"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// bulkSpan es un plazo hacia atrás; D en cero es todo.
type BulkSpan struct {
	Key, Label string
	D          time.Duration
}

var BulkSpans = []BulkSpan{
	{"24h", textos.OrgDSpanDay.En(idioma.ES), 24 * time.Hour},
	{"7d", textos.OrgDSpanWeek.En(idioma.ES), 7 * 24 * time.Hour},
	{"30d", textos.OrgDSpanMonth.En(idioma.ES), 30 * 24 * time.Hour},
	{"todo", textos.OrgDSpanAll.En(idioma.ES), 0},
}

// LabelIn es Label en el idioma de ctx.
func (b BulkSpan) LabelIn(ctx context.Context) string {
	switch b.Key {
	case "24h":
		return textos.OrgDSpanDay.T(ctx)
	case "7d":
		return textos.OrgDSpanWeek.T(ctx)
	case "30d":
		return textos.OrgDSpanMonth.T(ctx)
	case "todo":
		return textos.OrgDSpanAll.T(ctx)
	}
	return b.Label
}

// bulkReasonLabel es el nombre de un motivo de tanda en el idioma de ctx.
func bulkReasonLabel(ctx context.Context, r conv.Reason) string {
	switch r.Key {
	case "spam":
		return textos.OrgDBulkSpam.T(ctx)
	case "abuso":
		return textos.OrgDBulkAbuse.T(ctx)
	case "fuera-de-tema":
		return textos.OrgDBulkOffTopic.T(ctx)
	}
	return r.Label
}

// moderationBulkReasons son los motivos que sirven para una tanda («resuelto» no es de una oleada).
var ModerationBulkReasons = []conv.Reason{
	{Key: "spam", Label: textos.OrgDBulkSpam.En(idioma.ES)},
	{Key: "abuso", Label: textos.OrgDBulkAbuse.En(idioma.ES)},
	{Key: "fuera-de-tema", Label: textos.OrgDBulkOffTopic.En(idioma.ES)},
}
