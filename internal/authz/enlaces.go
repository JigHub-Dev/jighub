package authz

// OrgInvites y ProjectInvites: crear, ver y anular enlaces de invitación por la API, jh o MCP; en la web es lo que ya piden
// OrgMembersManage y ProjectAccess. Son de TokenMarked: un token los lleva solo si la persona los marca.
const (
	OrgInvites     Action = "org.invites"
	ProjectInvites Action = "project.invites"
)

func init() {
	orgMin[OrgInvites] = orgMin[OrgMembersManage]
	projectMin[ProjectInvites] = projectMin[ProjectAccess]
}
