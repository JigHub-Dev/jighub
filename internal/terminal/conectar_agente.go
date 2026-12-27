package terminal

import (
	"strings"

	"jighub/internal/terminalid"
)

// Conectar un agente por MCP al jighub en el que se entró: lo mismo que Ajustes → Conectar agente, para quien está en la terminal. No
// pide nada al servidor ni escribe en la configuración de ningún cliente: enseña las órdenes. El token nunca se imprime.

func ordenesConectar() []orden {
	return []orden{
		{ruta: "agente conectar", sinJSON: true, hacer: (*peticion).agenteConectar,
			ayuda: "Cómo conectar Claude Code, Codex o Cursor a este jighub por MCP: con un token en JIGHUB_TOKEN o autorizando en el navegador."},
		{ruta: "mcp", opts: "[--conjuntos a,b] [--solo-lectura]", valores: []string{"conjuntos"}, marcas: []string{"solo-lectura"}, sinJSON: true, hacer: (*peticion).servirMCP,
			ayuda: "Servidor MCP por entrada y salida estándar: reenvía a /mcp con tu sesión, sin poner el token en la configuración del cliente:\n" +
				"claude mcp add jighub -- " + terminalid.Nombre + " mcp\n" +
				"Pide un token personal o de agente (entrar --con-token); la sesión con código no vale. Con --conjuntos codigo,issues anuncia solo\n" +
				"esos conjuntos de herramientas y con --solo-lectura, solo las de lectura."},
	}
}

func (p *peticion) agenteConectar() error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	base := strings.TrimRight(s.Servidor, "/")
	url := base + "/mcp"
	add := "claude mcp add --transport http jighub " + url
	p.di("Servidor MCP de este jighub: %s", url)
	p.di("Con un token (créalo en %s/ajustes/tokens, o en %s/ajustes/agentes si el agente tiene cuenta propia, y guárdalo en JIGHUB_TOKEN):", base, base)
	p.di("Un agente con cuenta propia se da de alta con su proyecto en %s/ajustes/agentes: la cuenta y el acceso van en un envío, y su página trae las órdenes rellenas y dice si ya se conectó.", base)
	p.di("Al crearlo marca lo que vaya a hacer (solo viene marcado project.read): user.read (saber quién es), project.comment (tomar tareas y preguntar), project.propose y, para entrar al tronco, project.land. Además necesita un rol en el proyecto.")
	p.di("  Claude Code:  %s --header \"Authorization: Bearer $JIGHUB_TOKEN\"", add)
	p.di("  Codex, en ~/.codex/config.toml:")
	p.di("    [mcp_servers.jighub]")
	p.di("    url = \"%s\"", url)
	p.di("    bearer_token_env_var = \"JIGHUB_TOKEN\"")
	p.di("  Cursor, en ~/.cursor/mcp.json:")
	p.di("    {\"mcpServers\":{\"jighub\":{\"url\":\"%s\",\"headers\":{\"Authorization\":\"Bearer ${env:JIGHUB_TOKEN}\"}}}}", url)
	p.di("Sin token: %s y después /mcp dentro de Claude Code, para autorizarlo en el navegador.", add)
	p.di("Si esta instalación no registra aplicaciones sola, esa orden lleva además --client-id y --callback-port: %s/ajustes/conectar la da entera y dice cómo registrar la aplicación.", base)
	p.di("Para que además cambie el código en esta máquina con jig: antes de abrirlo, export JIG_AGENT=<su-nombre>; después que pida su carpeta con «jig start \"la tarea\"» (con --server y --project: «%s proyecto primeros-pasos <org/proyecto>»).", terminalid.Nombre)
	p.di("Con jigd en otra máquina, antes hace falta «jig login <dirección de jig>» (la dice «%s proyecto primeros-pasos»): da un código que quien responde por el agente aprueba en %s/dispositivo eligiendo el agente en «En nombre de». El token de la API no vale para jig; sin ese paso se entra igual con «%s escribir» o write_files.", terminalid.Nombre, base, terminalid.Nombre)
	p.di("Más, y la lista de herramientas: %s/ajustes/conectar. Para gastar menos contexto, ?toolsets=codigo,issues o ?readonly=1 en la dirección.", base)
	p.di("Sin el token en la configuración del cliente, si entraste con él (--con-token): claude mcp add jighub -- %s mcp (--conjuntos a,b y --solo-lectura recortan).", terminalid.Nombre)
	p.di("Sin MCP, un agente entra con «%s entrar %s --con-token» o, sin guardar nada, con JH_TOKEN y JH_SERVIDOR=%s. Que empiece por «%s guia».", terminalid.Nombre, base, base, terminalid.Nombre)
	return nil
}
