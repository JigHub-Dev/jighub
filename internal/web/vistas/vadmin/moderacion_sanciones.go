package vadmin

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

func ClipStr(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// SanctionVM es la página «Tu situación en el proyecto».
type SanctionVM struct {
	vbase.Page
	Ref       vbase.ProjectRef
	Rows      []vbase.SanctionView
	Conduct   community.Conduct
	Steps     []community.Step
	IsAgent   bool
	Root      string // @responsable, si quien mira es un agente
	CanAppeal bool
	OrgBlock  *OrgBlockView // la organización bloqueó a esta cuenta en todos sus proyectos (community/org_blocks.go)
}

// OrgBlockView es el aviso de un bloqueo de la organización para quien lo sufre.
type OrgBlockView struct {
	Org, Reason, By string
	At              time.Time
}

func untilLabel(t *time.Time) string {
	if t == nil {
		return ""
	}
	return community.UntilText(*t)
}
