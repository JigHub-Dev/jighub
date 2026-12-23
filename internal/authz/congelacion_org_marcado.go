package authz

// OrgFreeze: poner y quitar las congelaciones de toda la organización (internal/congelacion). En la web es OrgSettings, que
// ningún token lleva; este permiso cubre solo eso y se marca aparte. Como las de proyecto, las maneja una persona (con su
// sesión o con su token): la cuenta de un agente no, lleve lo que lleve.
const OrgFreeze Action = "org.freeze"

func init() {
	orgMin[OrgFreeze] = orgMin[OrgSettings]
	TerminalOnly, TokenMarked = append(TerminalOnly, OrgFreeze), append(TokenMarked, OrgFreeze)
}
