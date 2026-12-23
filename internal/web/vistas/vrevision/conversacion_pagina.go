package vrevision

import (
	"github.com/google/uuid"
	"jighub/internal/conv"
	"jighub/internal/review"
	"strconv"
)

// reviewsHref sigue las revisiones tras el puesto after, en la pestaña de revisión del cambio base.
func reviewsHref(base string, after int64) string {
	return base + "/revision?rtras=" + strconv.FormatInt(after, 10) + "#revision"
}

// reviewGap es el tramo sin cargar que va antes de la revisión i.
func reviewGap(gaps []review.Gap, i int) (review.Gap, bool) {
	for _, g := range gaps {
		if g.Before == i {
			return g, true
		}
	}
	return review.Gap{}, false
}

// entriesHref es la dirección que sigue la línea de tiempo tras el puesto after, en la página base.
func entriesHref(base string, after int64) string {
	return base + "?tras=" + strconv.FormatInt(after, 10) + "#conversacion"
}

// moreRepliesHref sigue las respuestas del hilo root tras el puesto after.
func moreRepliesHref(base string, root uuid.UUID, after int64) string {
	return base + "?hilo=" + root.String() + "&desde=" + strconv.FormatInt(after, 10) + "#c-" + root.String()
}

// replyGap es el tramo sin cargar que va antes de la respuesta i del hilo.
func replyGap(t conv.Thread, i int) (conv.ReplyGap, bool) {
	for _, g := range t.Gaps {
		if g.Before == i {
			return g, true
		}
	}
	return conv.ReplyGap{}, false
}
