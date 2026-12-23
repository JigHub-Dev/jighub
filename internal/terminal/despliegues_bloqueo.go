package terminal

// `jh entorno bloquear` y `jh entorno desbloquear`.

import (
	"net/http"
	"strings"
)

func (p *peticion) entornoBloquear() error {
	ruta, err := p.entornoRuta()
	if err != nil {
		return err
	}
	motivo := strings.TrimSpace(p.valores["motivo"])
	if motivo == "" {
		return uso("Falta --motivo: por qué se bloquea.")
	}
	return hecho(p, http.MethodPost, ruta+"/lock", nil, map[string]any{"reason": motivo}, func(x struct {
		Environment string `json:"environment"`
	}) {
		p.di("%s bloqueado: no empieza ningún despliegue, salvo la vuelta atrás.", linea(x.Environment))
	})
}

func (p *peticion) entornoDesbloquear() error {
	ruta, err := p.entornoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/unlock", nil, nil, func(x struct {
		Environment string `json:"environment"`
	}) {
		p.di("%s desbloqueado.", linea(x.Environment))
	})
}
