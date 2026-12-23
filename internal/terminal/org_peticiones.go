package terminal

// Pedir entrar en una organización: /api/v1/orgs/{org}/access-requests. Se contesta en la web.

import (
	"net/http"
	"time"
)

var (
	ordenPedirEntrar = orden{ruta: "organizacion pedir-entrar", args: "<organización>", opts: "[--nota T]", n: 1, valores: []string{"nota"},
		hacer: (*peticion).pedirEntrar, ayuda: "Pides entrar en una organización que puedes ver; lo contesta un dueño en la web. Un agente no puede."}
	ordenPedirEntrarRetirar = orden{ruta: "organizacion pedir-entrar-retirar", args: "<organización>", n: 1, hacer: (*peticion).pedirEntrarRetirar,
		ayuda: "Retira tu petición para entrar en una organización."}
	ordenPeticionesDeEntrada = orden{ruta: "organizacion peticiones-de-entrada", args: "<organización>", n: 1, hacer: (*peticion).peticionesDeEntrada,
		ayuda: "Quién espera entrar en la organización, para un dueño. Se acepta o se rechaza en la web."}
)

func (p *peticion) pedirEntrar() error {
	ruta, err := p.rutaOrg("/access-requests")
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if nota := p.valores["nota"]; nota != "" {
		cuerpo["note"] = nota
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(struct{}) { p.di("Pediste entrar en %s.", linea(p.args[0])) })
}

func (p *peticion) pedirEntrarRetirar() error {
	ruta, err := p.rutaOrg("/access-requests")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Petición retirada.") })
}

func (p *peticion) peticionesDeEntrada() error {
	ruta, err := p.rutaOrg("/access-requests")
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(rows []struct {
		Account   string    `json:"account"`
		Note      string    `json:"note"`
		CreatedAt time.Time `json:"created_at"`
	}) {
		if len(rows) == 0 {
			p.di("No hay peticiones esperando.")
		}
		for _, x := range rows {
			p.di("%s", partes("@"+linea(x.Account), fecha(x.CreatedAt), linea(x.Note)))
		}
	})
}
