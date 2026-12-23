package terminal

// «Recordármelo»: un aviso propio sobre una conversación.

import (
	"net/http"
	"strings"
)

func ordenesRecordatorios() []orden {
	const donde = "<org/proyecto> <issue|propuesta|discusion> <número>"
	return []orden{
		{ruta: "recordatorio ver", args: donde, n: 3, hacer: (*peticion).recordatorioVer,
			ayuda: "Cuándo te lo recordará."},
		{ruta: "recordatorio poner", args: donde + " <cuándo>", n: 4, hacer: (*peticion).recordatorioPoner,
			ayuda: "Recuérdamelo: 1h, manana, semana o AAAA-MM-DD. Aparece en «Para mirar»."},
		{ruta: "recordatorio quitar", args: donde, n: 3, hacer: (*peticion).recordatorioQuitar,
			ayuda: "Quita el recordatorio."},
	}
}

func (p *peticion) rutaDeRecordatorio() (string, error) {
	ruta, err := p.rutaDeResumen()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(ruta, "/summary") + "/reminder", nil
}

type recordatorioJSON struct {
	At string `json:"at"`
}

func (p *peticion) pintarRecordatorio(d recordatorioJSON) {
	if d.At == "" {
		p.di("No hay ningún recordatorio puesto.")
		return
	}
	p.di("Se recordará el %s.", linea(d.At))
}

func (p *peticion) recordatorioVer() error {
	ruta, err := p.rutaDeRecordatorio()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.pintarRecordatorio)
}

func (p *peticion) recordatorioPoner() error {
	ruta, err := p.rutaDeRecordatorio()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"when": p.args[3]}, func(d recordatorioJSON) {
		p.pintarRecordatorio(d)
		p.paraDeshacer("recordatorio quitar", p.args[0], p.args[1], p.args[2])
	})
}

func (p *peticion) recordatorioQuitar() error {
	ruta, err := p.rutaDeRecordatorio()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Recordatorio quitado.") })
}
