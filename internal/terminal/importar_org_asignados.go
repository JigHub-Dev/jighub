package terminal

// Los asignados de los issues, para `org importar`: con --cuentas, cada uno que tenga línea va a esa cuenta (POST
// …/issue-imports/{id}/assignees). Los demás siguen como texto en el issue: nadie se enlaza por llamarse igual.

import (
	"archive/zip"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

const mudanzaAsignados = 500 // issues por petición

type mudanzaAsignado struct {
	Number  int      `json:"number"`
	Handles []string `json:"handles"`
}

func (m *mudanza) asignados(slug, archivo string, z *zip.Reader) {
	if len(m.cuentas) == 0 {
		return
	}
	que := m.p.tr("los asignados de ") + m.destino + "/" + slug
	lineas, err := mudanzaLineas[struct {
		Number    int `json:"numero"`
		Assignees []struct {
			Name string `json:"nombre"`
		} `json:"asignados"`
	}](z, "issues/issues.jsonl")
	if err != nil {
		m.fallo(que, err)
		return
	}
	var lista []mudanzaAsignado
	for _, i := range lineas {
		var cuentas []string
		for _, a := range i.Assignees {
			if cuenta, ok := m.cuentas[a.Name]; ok && !slices.Contains(cuentas, cuenta) {
				cuentas = append(cuentas, cuenta)
			}
		}
		if len(cuentas) > 0 {
			lista = append(lista, mudanzaAsignado{i.Number, cuentas})
		}
	}
	if len(lista) == 0 {
		return
	}
	enlazados := 0
	var fuera []string
	for tanda := range slices.Chunk(lista, mudanzaAsignados) {
		datos, err := m.pedir(http.MethodPost, archivo+"/assignees", map[string]any{"assignees": tanda})
		var r struct {
			Assigned int      `json:"assigned"`
			Left     []string `json:"left"`
		}
		if err == nil && json.Unmarshal(datos, &r) != nil {
			err = noSeEntiende()
		}
		if err != nil {
			m.ajusteNo(que, err)
			return
		}
		enlazados += r.Assigned
		for _, c := range r.Left {
			if !slices.Contains(fuera, c) {
				fuera = append(fuera, c)
			}
		}
	}
	m.listo(m.p.tr("%s: %d enlazados con las cuentas de --cuentas"), que, enlazados)
	if len(fuera) > 0 {
		m.aMano(m.p.tr("%s: el proyecto no admite estas cuentas como responsables: %s."), que, strings.Join(fuera, ", "))
	}
}
