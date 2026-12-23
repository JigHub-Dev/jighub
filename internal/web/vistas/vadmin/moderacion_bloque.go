package vadmin

import (
	"jighub/internal/conv"
	"time"
)

// bulkSpan es un plazo hacia atrás; D en cero es todo.
type BulkSpan struct {
	Key, Label string
	D          time.Duration
}

var BulkSpans = []BulkSpan{
	{"24h", "Las últimas 24 horas", 24 * time.Hour},
	{"7d", "Los últimos 7 días", 7 * 24 * time.Hour},
	{"30d", "Los últimos 30 días", 30 * 24 * time.Hour},
	{"todo", "Todo", 0},
}

// moderationBulkReasons son los motivos que sirven para una tanda («resuelto» no es de una oleada).
var ModerationBulkReasons = []conv.Reason{{Key: "spam", Label: "Spam"}, {Key: "abuso", Label: "Abuso"}, {Key: "fuera-de-tema", Label: "Fuera de tema"}}
