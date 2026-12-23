package authz

// OrgAnnounce: publicar o quitar el aviso de la organización para sus miembros por la API, jh o MCP; en la web es lo que ya
// pide OrgSettings. Es de TokenMarked: un token lo lleva solo si la persona lo marca.
const OrgAnnounce Action = "org.announce"

func init() { orgMin[OrgAnnounce] = orgMin[OrgSettings] }
