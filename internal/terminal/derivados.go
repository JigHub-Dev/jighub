package terminal

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/firmado"
	"jighub/internal/terminalid"
)

// ---- derivar y traer lo nuevo del original ----

func (p *peticion) proyectoDerivar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if !reProyecto.MatchString(p.args[1]) {
		return uso("El destino se escribe organización/nombre.")
	}
	org, nombre, _ := strings.Cut(p.args[1], "/")
	in := map[string]any{"org": org, "slug": nombre, "name": p.valores["titulo"], "no_notes": p.marcas["sin-notas"]}
	if c := p.valores["cambio"]; c != "" {
		n, err := numero(strings.TrimPrefix(c, "@"), "--cambio")
		if err != nil {
			return err
		}
		in["tx"] = n
	}
	return hecho(p, http.MethodPost, base+"/forks", nil, in, func(v struct {
		Org  string `json:"org"`
		Slug string `json:"slug"`
		URL  string `json:"url"`
	}) {
		p.di("Derivado creado: %s/%s (privado): %s", linea(v.Org), linea(v.Slug), linea(v.URL))
		yo, copia, original := terminalid.Nombre, linea(v.Org)+"/"+linea(v.Slug), linea(p.args[0])
		p.di("Cambia tu copia: %s archivo cambiar %s <ruta> o %s escribir %s; con jig, %s proyecto primeros-pasos %s.", yo, copia, yo, copia, yo, copia)
		p.di("Cuando el cambio esté en ella, proponlo a %s: %s proponer --derivado %s --titulo T --publicar-privado (quien lea la propuesta verá esos cambios).", original, yo, copia)
		p.di("Para ponerla al día con el original: %s proyecto por-traer %s.", yo, copia)
	})
}

func (p *peticion) proyectoPorTraer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if c := p.valores["hasta"]; c != "" {
		n, err := numero(strings.TrimPrefix(c, "@"), "--hasta")
		if err != nil {
			return err
		}
		q.Set("until", strconv.FormatUint(n, 10))
	}
	return leer(p, base+"/upstream", q, func(v struct {
		Origin         string `json:"origin"`
		From           uint64 `json:"from"`
		To             uint64 `json:"to"`
		Tip            uint64 `json:"tip"`
		Resolve        string `json:"resolve"`
		Waiting        string `json:"waiting"`
		ReviewRequired bool   `json:"review_required"`
		Changes        []struct {
			Tx     uint64 `json:"tx"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
			firmado.Otros
		} `json:"changes"`
		Files []struct {
			Path string `json:"path"`
			Op   string `json:"op"`
		} `json:"files"`
		Clashes  []string `json:"clashes"`
		Excluded []string `json:"excluded"`
	}) {
		if v.Tip <= v.From {
			p.di("No hay nada que traer de %s: estás al día hasta @%d.", linea(v.Origin), v.From)
			return
		}
		p.di("El original %s va %d cambio(s) por delante de tu derivado.", linea(v.Origin), v.Tip-v.From)
		if v.Waiting != "" {
			p.di("Lo último que se trajo espera aprobación: hasta que se decida no se trae más.")
			return
		}
		p.di("De @%d a @%d:", v.From, v.To)
		for _, c := range v.Changes {
			p.di("  @%d %s: %s", c.Tx, linea(c.Junto(c.Agent)), linea(c.Motive))
		}
		for _, f := range v.Files {
			p.di("  %s %s", linea(f.Op), linea(f.Path))
		}
		for _, x := range v.Clashes {
			p.di("Choca: %s", linea(x))
		}
		for _, x := range v.Excluded {
			p.di("No entra por aquí: %s", linea(x))
		}
		switch {
		case v.ReviewRequired:
			p.di("El proyecto exige revisión: no se puede traer así.")
		case len(v.Clashes) > 0:
			p.di("Hay choques y no entra nada. %s", linea(v.Resolve))
			yo, copia := terminalid.Nombre, linea(p.args[0])
			p.di("Sin jig, para cada archivo que choca: guarda aparte tu versión (%s archivo ver %s RUTA --a mia), baja la del original (%s archivo ver %s RUTA --cambio @%d --a RUTA),", yo, copia, yo, linea(v.Origin), v.To)
			p.di("escríbela en tu copia (%s escribir %s --base @N --motivo T --poner RUTA; si allí no existe, --borrar RUTA), trae otra vez y vuelve a aplicar lo tuyo.", yo, copia)
		case len(v.Files) == 0 && len(v.Excluded) > 0:
			p.di("En este tramo solo cambia jig.toml, que por aquí no entra: no se puede traer así.")
		case len(v.Files) == 0:
			p.di("Tu derivado ya tiene ese contenido. Para dejarlo al día: jh proyecto traer %s --desde @%d --hasta @%d", linea(p.args[0]), v.From, v.To)
		default:
			p.di("Para entrarlo: jh proyecto traer %s --desde @%d --hasta @%d", linea(p.args[0]), v.From, v.To)
		}
	})
}

func (p *peticion) proyectoTraer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	in := map[string]any{}
	for opcion, campo := range map[string]string{"desde": "from", "hasta": "to"} {
		n, err := numero(strings.TrimPrefix(p.valores[opcion], "@"), "--"+opcion)
		if err != nil {
			return err
		}
		in[campo] = n
	}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	return hecho(p, http.MethodPost, base+"/upstream", nil, in, func(v struct {
		Tx       uint64   `json:"tx"`
		Approval string   `json:"approval"`
		Nothing  bool     `json:"nothing"`
		Excluded []string `json:"excluded"`
	}) {
		switch {
		case v.Nothing:
			p.di("El derivado ya tenía ese contenido.")
		case v.Approval != "":
			p.di("Toca una zona protegida: espera aprobación (%s) y todavía no entró.", linea(v.Approval))
		default:
			p.di("Entró como @%d.", v.Tx)
		}
		for _, x := range v.Excluded {
			p.di("Quedó fuera: %s", linea(x))
		}
	})
}
