package terminal

// Las claves y contraseñas filtradas que jighub encontró en el código de un proyecto. Nunca llega el valor.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var estadosClave = map[string]string{"abierta": "open", "rotada": "rotated", "falsa": "false_positive"}

func ordenesClaves() []orden {
	return []orden{
		{ruta: "claves-filtradas", args: argsProyecto, opts: "[--estado abierta|rotada|falsa] [--ruta R] [--cambio @N] " + optPagina, n: 1, valores: append([]string{"estado", "ruta", "cambio"}, paginadas...), hacer: (*peticion).claves,
			ayuda: "Las claves y contraseñas encontradas en el código y su historia: tipo, archivo y @N, sin el valor, y qué hacer. --cambio: las que trajo ese @N.\nPide poder entrar cambios. Quitarla del archivo no basta: la rota donde se usa y la marca una persona, en la dirección de cada una."},
		{ruta: "clave-filtrada marcar", args: "<org/proyecto> <id> <rotada|falsa|abierta>", n: 3, hacer: (*peticion).claveMarcar,
			ayuda: "Marca una clave: rotada (ya se cambió donde se usa), falsa (no era una clave) o abierta. Solo personas con los ajustes del proyecto."},
		{ruta: "clave-filtrada ajustes", args: argsProyecto, opts: "[--buscar si|no] [--retener si|no]", n: 1, valores: []string{"buscar", "retener"}, hacer: (*peticion).claveAjustes,
			ayuda: "Si se buscan claves filtradas (de fábrica, no) y si se retiene lo que las traiga y entre por jighub (no lo que entra directo con jig). Sin opciones, los\nenseña. Cambiarlos pide los ajustes del proyecto; un agente que los tenga enciende y apaga la búsqueda (--buscar), y --retener es de personas."},
	}
}

func (p *peticion) claves() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v, ok := p.valores["estado"]; ok {
		if estadosClave[v] == "" {
			return uso("--estado es abierta, rotada o falsa.")
		}
		q.Set("state", estadosClave[v])
	}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v, ok := p.valores["cambio"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--cambio")
		if err != nil {
			return err
		}
		q.Set("tx", n10(n))
	}
	return lista(p, base+"/secrets", q, "No hay claves filtradas que cumplan eso. «clave-filtrada ajustes» dice si se buscan.", func(x struct {
		ID      string    `json:"id"`
		Label   string    `json:"label"`
		Path    string    `json:"path"`
		Line    int       `json:"line"`
		Tx      uint64    `json:"tx"`
		State   string    `json:"state"`
		Held    bool      `json:"held"`
		FoundAt time.Time `json:"found_at"`
		Advice  string    `json:"advice"`
		URL     string    `json:"url"`
	}) {
		estado := linea(x.State)
		for es, en := range estadosClave {
			if en == x.State {
				estado = es
			}
		}
		if x.Held {
			estado += ", retenida"
		}
		cambio := p.tr("sin entrar")
		if x.Tx > 0 {
			cambio = "@" + n10(x.Tx)
		}
		p.di("%s", partes(linea(x.Label), linea(x.Path)+":"+strconv.Itoa(x.Line), cambio, estado, fecha(x.FoundAt), "id "+linea(x.ID)))
		if x.State == "open" && x.Advice != "" {
			p.di("  Qué hacer: %s", linea(x.Advice))
		}
		if x.URL != "" {
			p.di("  %s", linea(x.URL))
		}
	})
}

func (p *peticion) claveMarcar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	estado := estadosClave[p.args[2]]
	if estado == "" {
		return uso("El estado es rotada, falsa o abierta.")
	}
	return hecho(p, http.MethodPut, base+"/secrets/"+url.PathEscape(id)+"/state", nil, map[string]any{"state": estado}, func(struct{}) {
		p.di("Marcada como %s.", p.args[2])
	})
}

func (p *peticion) claveAjustes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	for opcion, campo := range map[string]string{"buscar": "detect", "retener": "hold"} {
		switch v, ok := p.valores[opcion]; {
		case !ok:
		case v == "si":
			cuerpo[campo] = true
		case v == "no":
			cuerpo[campo] = false
		default:
			return uso("--" + opcion + " es si o no.")
		}
	}
	metodo, mandado := http.MethodGet, any(nil)
	if len(cuerpo) > 0 {
		metodo, mandado = http.MethodPut, cuerpo
	}
	return hecho(p, metodo, base+"/secrets/settings", nil, mandado, func(x struct {
		Detect bool `json:"detect"`
		Hold   bool `json:"hold"`
	}) {
		p.di("Buscar claves %s, retener lo que las traiga %s.", siNo(x.Detect), siNo(x.Hold))
	})
}
