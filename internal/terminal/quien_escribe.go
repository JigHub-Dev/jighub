package terminal

// Qué es en el proyecto quien abrió un issue o una propuesta (GET …/relations): «Primera vez», «Ha colaborado»… y dónde mirar
// lo que ya hizo. Se dice al verlo, para saber con quién se habla antes de contestar.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

// quienEscribe no dice nada si no consta o no se pudo leer: la ficha sale igual. sujeto es issue o proposal.
func (p *peticion) quienEscribe(cuenta, sujeto string, numero int) {
	base, err := p.proyecto(0)
	if err != nil || cuenta == "" {
		return
	}
	datos, err := p.api(http.MethodGet, base+"/relations", url.Values{"user": {cuenta}, "subject": {sujeto + "/" + strconv.Itoa(numero)}}, nil)
	if err != nil {
		return
	}
	var v struct {
		Data []struct {
			Relation string `json:"relation"`
			Label    string `json:"label"`
			AgentOf  string `json:"agent_of"`
		} `json:"data"`
	}
	if json.Unmarshal(datos, &v) != nil || len(v.Data) == 0 {
		return
	}
	r := v.Data[0]
	var dicho []string
	if r.Label != "" {
		dicho = append(dicho, "en este proyecto: "+linea(r.Label))
	}
	if r.AgentOf != "" {
		dicho = append(dicho, "agente de "+arroba(r.AgentOf))
	}
	if len(dicho) == 0 {
		return
	}
	p.di("%s, %s.", arroba(cuenta), strings.Join(dicho, ", "))
	if r.Relation != "maintains" && r.Relation != "member" {
		p.di("Lo suyo aquí: %[1]s propuestas %[2]s --autor %[3]s --estado all · %[1]s issues %[2]s --autor %[3]s --estado all", terminalid.Nombre, linea(p.args[0]), linea(cuenta))
	}
}
