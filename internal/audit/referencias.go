package audit

// Referencias automáticas de un proyecto y de una organización (docs/diseno/referencias-automaticas.md).
const (
	ProjectAutolinkAdded   = "project.autolink.added"
	ProjectAutolinkRemoved = "project.autolink.removed"
	ProjectAutolinkChanged = "project.autolink.changed"
	OrgAutolinkAdded       = "org.autolink.added"
	OrgAutolinkChanged     = "org.autolink.changed"
	OrgAutolinkRemoved     = "org.autolink.removed"
)
