package terminal

// ---- quién sigue a quién: «yo» es quien tiene la sesión ----

import (
	"encoding/json"
	"net/http"
	"net/url"
)

func ordenesSeguidores() []orden {
	return []orden{
		{ruta: "cuenta trabajo", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaTrabajo, ayuda: "Qué ha hecho una persona o un agente en los proyectos que puedes leer."},
		{ruta: "cuenta seguidores", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaSeguidores, ayuda: "Quién sigue a una persona o a un agente."},
		{ruta: "cuenta siguiendo", args: "<nombre|yo>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).cuentaSiguiendo, ayuda: "A quién sigue: personas, agentes y organizaciones."},
	}
}

func (p *peticion) cuentaSeguidores() error {
	return p.seguidos("followers", p.tr("No la sigue nadie que puedas ver."))
}

func (p *peticion) cuentaSiguiendo() error {
	return p.seguidos("following", p.tr("No sigue a nadie que puedas ver."))
}

// cuentaTrabajo son las tareas recientes, la última primero.
func (p *peticion) cuentaTrabajo() error {
	name, q, err := p.cuentaYPagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/users/"+name+"/work", q, "No hay trabajo de los últimos 90 días en proyectos que puedas leer.", func(x struct {
		Project  string `json:"project"`
		Motive   string `json:"motive"`
		LastTx   int64  `json:"last_tx"`
		Reverted bool   `json:"reverted"`
	}) {
		mark := ""
		if x.Reverted {
			mark = p.tr("  (con revertidos)")
		}
		p.di("%s @%d%s  %s", linea(x.Project), x.LastTx, mark, p.motivoCorto(x.Motive))
	})
}

// cuentaYPagina es la cuenta del primer argumento, lista para la ruta, y la página pedida.
func (p *peticion) cuentaYPagina() (string, url.Values, error) {
	if p.args[0] == "yo" {
		datos, err := p.api(http.MethodGet, "/api/v1/user", nil, nil)
		if err != nil {
			return "", nil, err
		}
		var me struct {
			Handle string `json:"handle"`
		}
		if json.Unmarshal(datos, &me) != nil || me.Handle == "" {
			return "", nil, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		p.args[0] = me.Handle
	}
	name, err := p.cuentaRuta()
	if err != nil {
		return "", nil, err
	}
	q, err := p.pagina()
	return name, q, err
}

func (p *peticion) seguidos(lado, vacia string) error {
	name, q, err := p.cuentaYPagina()
	if err != nil {
		return err
	}
	kinds := map[string]string{"person": "persona", "agent": "agente", "org": p.tr("organización")}
	return lista(p, "/api/v1/users/"+name+"/"+lado, q, vacia, func(x struct {
		Kind   string `json:"kind"`
		Handle string `json:"handle"`
	}) {
		p.di("%s  (%s)", linea(x.Handle), kinds[x.Kind])
	})
}
