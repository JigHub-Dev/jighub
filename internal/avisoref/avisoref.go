// Package avisoref dice, de la dirección web de un aviso, con qué orden de jh o herramienta MCP se abre lo que cuenta: quien
// solo tiene una terminal o un cliente MCP no puede seguir un enlace.
package avisoref

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

var segment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// trunkStep es el rango de un solo cambio de un tronco (ui.TrunkChangeHref): «v1@2..v1@3».
var trunkStep = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*)@([0-9]+)\.\.([A-Za-z0-9][A-Za-z0-9._-]*)@([0-9]+)$`)

// Open devuelve la orden de jh (sin el nombre del programa) y la llamada MCP; vacías si la dirección no es de algo que se
// abra así. La orden y la llamada solo llevan partes comprobadas de la dirección.
func Open(link string) (command, call string) {
	u, err := url.Parse(link)
	if err != nil {
		return "", ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	// …/org/proyecto/sección[/cuál]
	for i := len(parts) - 1; i >= 2 && i >= len(parts)-2; i-- {
		org, name := parts[i-2], parts[i-1]
		if !segment.MatchString(org) || !segment.MatchString(name) {
			continue
		}
		id := ""
		if i+1 < len(parts) {
			id = parts[i+1]
		}
		project := org + "/" + name
		arg := `project="` + project + `"`
		n, err := strconv.ParseUint(id, 10, 63)
		number := strconv.FormatUint(n, 10)
		numbered := err == nil && n > 0
		switch parts[i] {
		case "issues":
			if numbered {
				return "issue ver " + project + " " + number, "get_issue " + arg + " number=" + number
			}
		case "propuestas":
			if numbered {
				return "propuesta ver " + project + " " + number, "get_review " + arg + " proposal=" + number
			}
		case "cambio":
			if numbered {
				command = "cambio ver " + project + " @" + number
				if t := u.Query().Get("tronco"); t != "" && segment.MatchString(t) {
					command += " --tronco " + t
				}
				return command, "get_review " + arg + " change=" + number
			}
		case "comparar":
			if m := trunkStep.FindStringSubmatch(id); m != nil && m[1] == m[3] {
				from, errFrom := strconv.ParseUint(m[2], 10, 63)
				to, errTo := strconv.ParseUint(m[4], 10, 63)
				if errFrom == nil && errTo == nil && from > 0 && to == from+1 {
					a, b := strconv.FormatUint(from, 10), strconv.FormatUint(to, 10)
					return "cambio ver " + project + " @" + b + " --tronco " + m[1],
						"compare_changes " + arg + " from=" + a + " to=" + b + ` trunk="` + m[1] + `"`
				}
			}
		case "troncos":
			// El aviso de un incidente de otro tronco enlaza a él y dice cuál en el fragmento; sin eso, es otra cosa del tronco.
			t := u.Query().Get("tronco")
			if inc, err := strconv.ParseUint(strings.TrimPrefix(u.Fragment, "incidente-"), 10, 63); err == nil && inc > 0 &&
				strings.HasPrefix(u.Fragment, "incidente-") && segment.MatchString(t) {
				id := strconv.FormatUint(inc, 10)
				return "incidente ver " + project + " " + id + " --tronco " + t, "incidents " + arg + " id=" + id + ` trunk="` + t + `"`
			}
		case "discusiones":
			if numbered {
				return "discusion ver " + project + " " + number, "get_discussion " + arg + " number=" + number
			}
		case "preguntas":
			if q, err := uuid.Parse(strings.TrimPrefix(u.Fragment, "p-")); err == nil {
				return "pregunta ver " + project + " " + q.String(), "get_answer " + arg + ` id="` + q.String() + `"`
			}
		case "aprobaciones":
			return "aprobaciones " + project, "waiting_for_me"
		case "incidentes":
			if numbered {
				return "incidente ver " + project + " " + number, "incidents " + arg + " id=" + number
			}
			return "incidentes " + project, "incidents " + arg
		case "verificacion":
			return "incidentes " + project, "incidents " + arg
		case "despliegues":
			if d, err := uuid.Parse(id); err == nil {
				return "despliegue ver " + project + " " + d.String(), "get_deployment " + arg + ` id="` + d.String() + `"`
			}
		}
	}
	return "", ""
}
