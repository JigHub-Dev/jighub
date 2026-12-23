package authz

// Lo que hace falta para una acción, para que un «no» diga qué falta. Sale de las mismas tablas que decide Can y no lee nada
// de ningún proyecto ni de ninguna organización: es lo mismo para todos, así que se puede contar a quien se le niega.

// Needs es lo que pide una acción de proyecto o de organización. Role vacío: no depende del rol.
type Needs struct {
	Role      Role
	HumanOnly bool // la decide una persona (los de TokenMarked admiten además un agente con el permiso marcado)
	OrgOwner  bool // la decide un dueño de la organización
	OfOrg     bool // el rol es el de la organización, no el del proyecto
}

// NeedsOf dice qué pide la acción.
func NeedsOf(a Action) Needs {
	if r, ok := projectMin[a]; ok {
		return Needs{Role: r.role, HumanOnly: r.humanOnly, OrgOwner: r.orgOwner}
	}
	if r, ok := orgMin[a]; ok {
		return Needs{Role: r.role, HumanOnly: r.humanOnly, OfOrg: true}
	}
	switch a {
	case UserBlocks, UserNotifySettings, OrgCreate, UserReplies, AgentCreate, TokenManage, AgentManage, InstanceManage:
		return Needs{HumanOnly: true}
	}
	return Needs{}
}

// TokenPermission es el permiso que un token tiene que llevar para esa acción: casi siempre ella misma.
func TokenPermission(a Action) Action {
	switch a {
	case ProjectWiki:
		return ProjectLand
	case ProjectSite, OrgBoardPublish:
		return ProjectVisibility
	}
	return a
}

// Carries dice si el alcance declara el permiso de la acción en alguna parte. No mira a qué proyectos llega ni el rol.
func (t *TokenScope) Carries(a Action) bool {
	if t == nil {
		return true
	}
	p := TokenPermission(a)
	if t.Permissions[p] || (p == PackageRead && (t.Permissions[ProjectRead] || t.Permissions[PackagePublish])) {
		return true
	}
	return false
}

// TokenCanCarry dice si algún token puede llevar el permiso de la acción.
func TokenCanCarry(a Action) bool {
	p := TokenPermission(a)
	return IsTokenGrantable(p) || IsTerminalOnly(p) || IsPersonalOnly(p)
}
