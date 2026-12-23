package terminal

// La ayuda que no deja commits (responder, revisar, documentar, probar, traducir, diseñar), que quien mantiene anota a mano.

import (
	"net/http"
	"net/url"
	"strings"
)

func ordenesReconocidas() []orden {
	return []orden{
		{ruta: "proyecto reconocer", args: "<org/proyecto> <cuenta> <ayuda>", n: 3, hacer: (*peticion).reconocer,
			ayuda: "Anota una ayuda que no deja commits: responder, revisar, documentar, probar, traducir o disenar. Sale en quién contribuye,\nen el perfil y en los créditos, sin cifras. Lo hace quien mantiene (project.settings)."},
		{ruta: "proyecto reconocimiento quitar", args: "<org/proyecto> <cuenta>", opts: "[--tipo T]", n: 2, valores: []string{"tipo"}, hacer: (*peticion).reconocimientoQuitar,
			ayuda: "Quita lo anotado. Si la cuenta es la tuya (o tu agente), te quitas y no te vuelven a anotar en el proyecto. Si es de otra,\nlo hace quien mantiene; --tipo deja las demás."},
		{ruta: "proyecto reconocimiento volver", args: "<org/proyecto> <cuenta>", n: 2, hacer: (*peticion).reconocimientoVolver,
			ayuda: "Deshace haberte quitado. Solo una persona, sobre lo suyo o lo de su agente."},
	}
}

// reconocidaRuta es la ruta del proyecto y la cuenta del segundo argumento, sin @.
func (p *peticion) reconocidaRuta() (base, cuenta string, err error) {
	if base, err = p.proyecto(0); err != nil {
		return "", "", err
	}
	cuenta = strings.TrimPrefix(strings.TrimSpace(p.args[1]), "@")
	if cuenta == "" || cuenta == "." || cuenta == ".." || strings.Contains(cuenta, "/") {
		return "", "", uso("Di el nombre de la cuenta, sin @.")
	}
	return base, cuenta, nil
}

type reconocidaJSON struct {
	Handle   string `json:"handle"`
	Kind     string `json:"kind"`
	Declined bool   `json:"declined"`
}

func (p *peticion) reconocer() error {
	base, cuenta, err := p.reconocidaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/help-credits", nil, map[string]any{"handle": cuenta, "kind": p.args[2]}, func(x reconocidaJSON) {
		p.di("Anotado: @%s (%s).", linea(x.Handle), linea(x.Kind))
	})
}

func (p *peticion) reconocimientoQuitar() error {
	base, cuenta, err := p.reconocidaRuta()
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["tipo"]; v != "" {
		q.Set("kind", v)
	}
	return hecho(p, http.MethodDelete, base+"/help-credits/"+url.PathEscape(cuenta), q, nil, func(x reconocidaJSON) {
		if x.Declined {
			p.di("Te quitaste de los reconocimientos de este proyecto. Para volver: jh proyecto reconocimiento volver.")
			return
		}
		p.di("Quitado lo anotado a @%s.", linea(x.Handle))
	})
}

func (p *peticion) reconocimientoVolver() error {
	base, cuenta, err := p.reconocidaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, base+"/help-credits/"+url.PathEscape(cuenta)+"/restore", nil, nil, func(x reconocidaJSON) {
		p.di("Vuelve a salir lo anotado a @%s.", linea(x.Handle))
	})
}
