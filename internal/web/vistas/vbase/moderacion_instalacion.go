package vbase

import (
	"jighub/internal/community"
	"time"
)

// OrgBlockRow es una cuenta bloqueada en una organización.
type OrgBlockRow struct {
	ID, Handle, Name, Kind, Reason, By string
	At                                 time.Time
	Until                              *time.Time // nil: sin fin
}

// OrgModerationVM es la pestaña de moderación de una organización.
type OrgModerationVM struct {
	OrgVM
	Blocks         []OrgBlockRow
	Limit          *LimitRow // el vigente de la organización
	LimitHistory   []LimitRow
	LimitKinds     []community.LimitKind
	LimitDurations []community.LimitDuration
	DefaultNewDays int
	HoldOn         bool               // retener primeras contribuciones en todos sus proyectos (primeras.go)
	Caps           community.OpenCaps // topes de abiertos de toda la organización (moderacion_topes_org.go)
}
