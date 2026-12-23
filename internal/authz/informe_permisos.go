package authz

// «Quién puede qué» (internal/accounts/quien_puede.go): el informe de dónde le viene a cada quien cada permiso, de una
// organización o de un proyecto. En la web lo ve quien administra: dueños de la organización o del proyecto. Lo propio lo ve
// cada quien sin esto. Son de TokenMarked: un token lo lleva solo si la persona lo marca, porque enseña quién tiene qué.
const (
	OrgAccessReport     Action = "org.access.read"
	ProjectAccessReport Action = "project.access.read"
)

func init() {
	orgMin[OrgAccessReport] = orgMin[OrgMembersManage]
	projectMin[ProjectAccessReport] = projectMin[ProjectAccess]
	TerminalOnly = append(TerminalOnly, OrgAccessReport, ProjectAccessReport)
	TokenMarked = append(TokenMarked, OrgAccessReport, ProjectAccessReport)
}
