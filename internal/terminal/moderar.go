package terminal

// ---- moderar: los límites que pone quien mantiene. Solo una persona los cambia; el servidor se lo niega a un agente ----

import (
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func ordenesModeracion() []orden {
	return []orden{
		{ruta: "moderar topes", args: "<org/proyecto>", opts: "[--issues N] [--propuestas N] [--discusiones N]", n: 1,
			valores: []string{"issues", "propuestas", "discusiones"}, hacer: (*peticion).moderarTopes,
			ayuda: "Cuántos issues, propuestas y discusiones puede tener abiertos a la vez quien no es del proyecto (0: sin tope).\nSin opciones, enseña los que hay. Cambiarlos es de una persona que mantiene el proyecto."},
		{ruta: "moderar limite ver", args: "<org/proyecto>", n: 1, hacer: (*peticion).moderarLimiteVer,
			ayuda: "Los límites temporales de interacción vigentes, del proyecto y de su organización."},
		{ruta: "moderar limite poner", args: "<org/proyecto> <miembros|sin-lands|recien-llegados>", opts: "--plazo 24h|3d|7d|1m|3m|6m [--dias N] [--motivo <texto>]", n: 2,
			valores: []string{"plazo", "dias", "motivo"}, hacer: (*peticion).moderarLimitePoner,
			ayuda: "Durante el plazo solo participan los miembros, quien ya entró un cambio (sin-lands) o las cuentas que no son recién llegadas.\nEs de una persona que mantiene el proyecto."},
		{ruta: "moderar limite quitar", args: "<org/proyecto>", n: 1, hacer: (*peticion).moderarLimiteQuitar,
			ayuda: "Quita el límite del proyecto antes de que venza. Es de una persona que mantiene el proyecto."},
		{ruta: "moderar reportes", hacer: (*peticion).moderarReportes,
			ayuda: "En qué quedó lo que reportaste: sin revisar, se actuó o no se actuó. No lleva datos de la otra parte."},
		{ruta: "moderar retiradas", hacer: (*peticion).moderarRetiradas,
			ayuda: "Lo que quien modera ocultó o retiró de tu cuenta, con el motivo y en qué quedó una apelación. Apelar lo hace una persona en la web."},
		{ruta: "moderar situacion", args: "<org/proyecto>", n: 1, hacer: (*peticion).moderarSituacion, // situacion.go
			ayuda: "Tus sanciones en un proyecto y el bloqueo de su organización, con la nota que te dejaron: sirve para saber por qué no puedes\nescribir. Apelar lo hace una persona en la web."},
	}
}

type topesVistos struct {
	Issues      int `json:"issues"`
	Proposals   int `json:"proposals"`
	Discussions int `json:"discussions"`
}

func (t topesVistos) lineas() [][2]any {
	return [][2]any{{"Issues", t.Issues}, {"Propuestas", t.Proposals}, {"Discusiones", t.Discussions}}
}

func (p *peticion) pintarTopes(t topesVistos) {
	for _, l := range t.lineas() {
		if l[1].(int) == 0 {
			p.di("%s: sin tope de abiertos.", l[0])
			continue
		}
		p.di("%s: hasta %d a la vez.", l[0], l[1])
	}
}

func (p *peticion) moderarTopes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	for _, par := range [][2]string{{"issues", "issues"}, {"propuestas", "proposals"}, {"discusiones", "discussions"}} {
		v, ok := p.valores[par[0]]
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(v, 10, 32) // 0 vale: quita el tope
		if err != nil {
			return uso("--" + par[0] + " es un número; 0 es sin tope.")
		}
		cuerpo[par[1]] = n
	}
	if len(cuerpo) > 0 {
		return hecho(p, http.MethodPatch, base+"/moderation/open-caps", nil, cuerpo, p.pintarTopes)
	}
	return leer(p, base+"/contributing", url.Values{}, func(c struct {
		Participation struct {
			OpenCaps    topesVistos  `json:"open_caps"`
			OrgOpenCaps *topesVistos `json:"org_open_caps"`
		} `json:"participation"`
	}) {
		p.pintarTopes(c.Participation.OpenCaps)
		if m := c.Participation.OrgOpenCaps; m != nil {
			p.di("Además, la organización pone topes entre todos sus proyectos:")
			p.pintarTopes(*m)
		}
	})
}

func (p *peticion) moderarLimiteVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/contributing", url.Values{}, func(c struct {
		Participation struct {
			Limits []struct {
				Scope string    `json:"scope"`
				Kind  string    `json:"kind"`
				Until time.Time `json:"until"`
			} `json:"limits"`
		} `json:"participation"`
	}) {
		if len(c.Participation.Limits) == 0 {
			p.di("No hay límites de interacción vigentes.")
		}
		for _, l := range c.Participation.Limits {
			donde := "del proyecto"
			if l.Scope == "org" {
				donde = p.tr("de la organización")
			}
			p.di("Límite %s: %s, hasta %s.", donde, linea(l.Kind), l.Until.UTC().Format("2006-01-02 15:04 UTC"))
		}
	})
}

func (p *peticion) moderarLimitePoner() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	kind := p.args[1]
	if kind != "miembros" && kind != "sin-lands" && kind != "recien-llegados" {
		return uso("La categoría es miembros, sin-lands o recien-llegados.")
	}
	if p.valores["plazo"] == "" {
		return uso("Falta --plazo: 24h, 3d, 7d, 1m, 3m o 6m.")
	}
	cuerpo := map[string]any{"kind": kind, "duration": p.valores["plazo"]}
	if err := p.enteros(cuerpo, [2]string{"dias", "new_days"}); err != nil {
		return err
	}
	p.dados(cuerpo, [2]string{"motivo", "reason"})
	return hecho(p, http.MethodPut, base+"/moderation/limit", nil, cuerpo, func(l struct {
		Kind  string    `json:"kind"`
		Until time.Time `json:"until"`
	}) {
		p.di("Límite puesto: %s, hasta %s.", linea(l.Kind), l.Until.UTC().Format("2006-01-02 15:04 UTC"))
	})
}

func (p *peticion) moderarLimiteQuitar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/moderation/limit", nil, nil, func(r struct {
		Lifted bool `json:"lifted"`
	}) {
		if !r.Lifted {
			p.di("El proyecto no tenía ningún límite.")
			return
		}
		p.di("Límite quitado.")
	})
}
