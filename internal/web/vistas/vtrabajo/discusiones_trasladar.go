package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// discussionMovedHref es la dirección de una discusión de otro proyecto de la misma organización.
func DiscussionMovedHref(ref vbase.ProjectRef, slug string, n int) string {
	return "/" + ref.Org.Slug + "/" + slug + "/discusiones/" + strconv.Itoa(n)
}
