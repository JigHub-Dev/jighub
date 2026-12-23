package authz

// OrgTeams: crear equipos y poner y quitar personas por la API, jh o MCP; en la web es lo que ya pide OrgTeamsManage. Es de
// TokenMarked: un token lo lleva solo si la persona lo marca.
const OrgTeams Action = "org.teams"

func init() { orgMin[OrgTeams] = orgMin[OrgTeamsManage] }
