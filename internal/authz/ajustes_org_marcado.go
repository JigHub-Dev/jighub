package authz

// OrgDefaults: lo que una organización pone a sus proyectos (con qué nacen, las referencias automáticas y de qué proyecto
// salen sus discusiones). En la web es OrgSettings, que ningún token lleva; este permiso cubre solo eso, se marca aparte y
// del agente pide además que quien responde por él sea dueño hoy (marcados.go).
const OrgDefaults Action = "org.defaults"

func init() {
	orgMin[OrgDefaults] = orgMin[OrgSettings]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgDefaults), append(TokenMarked, OrgDefaults)
}
