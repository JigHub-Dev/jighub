package vtrabajo

import (
	"jighub/internal/community"
)

// DuplicatesVM son los parecidos que se ofrecen bajo el título.
type DuplicatesVM struct {
	Base  string // …/issues/ o …/discusiones/
	Items []community.DuplicateCandidate
}
