package terminal

// Los troncos de un proyecto (las ramas de versión de jig) y llevar un @N de principal a uno de ellos (`jig graft`), como en
// la web y en /mcp. Lo decide todo /api/v1. Nombres, propósitos y motivos son texto de otros.

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

type troncoJSON struct {
	// Grafts son los injertos que salieron de él y los que entraron (to_trunk es él).
	Grafts []struct {
		FromTrunk string `json:"from_trunk"`
		FromTx    uint64 `json:"from_tx"`
		FromTo    uint64 `json:"from_to"`
		ToTrunk   string `json:"to_trunk"`
		ToTx      uint64 `json:"to_tx"`
		Exact     bool   `json:"exact"`
	} `json:"grafts"`
	Name      string `json:"name"`
	Principal bool   `json:"principal"`
	Purpose   string `json:"purpose"`
	State     string `json:"state"`
	Tip       uint64 `json:"tip"`
	Green     uint64 `json:"green"`
	Incident  bool   `json:"incident"`
	Origin    *struct {
		Trunk string `json:"trunk"`
		Tx    uint64 `json:"tx"`
	} `json:"origin"`
	Ahead     uint64    `json:"ahead"`
	Unknown   bool      `json:"ahead_unknown"`
	Behind    uint64    `json:"behind"`
	Owner     string    `json:"owner"`
	Proposal  int       `json:"proposal"`
	ClosesAt  time.Time `json:"closes_at"`
	CloseWhy  string    `json:"close_reason"`
	GraftedTo string    `json:"grafted_to"`
}

func (t troncoJSON) linea() string {
	estado := "abierto"
	if t.State == "closed" {
		estado = "cerrado"
	}
	s := []string{linea(t.Name), estado, "@" + n10(t.Tip)}
	if t.Green > 0 {
		s = append(s, "verde @"+n10(t.Green))
	}
	if t.Incident {
		s = append(s, "incidente")
	}
	if t.Origin != nil {
		s = append(s, "de "+linea(t.Origin.Trunk)+"@"+n10(t.Origin.Tx))
	}
	switch {
	case t.Unknown:
		s = append(s, "no se sabe qué falta por llevar (su origen falta o está roto)")
	case t.Ahead > 0:
		s = append(s, "faltan por llevar "+n10(t.Ahead))
	}
	if t.Proposal > 0 {
		s = append(s, "propuesta "+strconv.Itoa(t.Proposal))
	}
	if t.State != "closed" && !t.ClosesAt.IsZero() {
		s = append(s, "se cierra solo el "+fecha(t.ClosesAt))
	}
	s = append(s, linea(t.Owner), linea(t.Purpose))
	return partes(s...)
}

func (p *peticion) troncos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return leer(p, base+"/trunks", q, func(x struct {
		Trunks []troncoJSON `json:"trunks"`
		Data   []troncoJSON `json:"data"`
		Open   int          `json:"open"`
		Max    int          `json:"max"`
		Next   *string      `json:"next_cursor"`
	}) {
		for _, t := range append(x.Trunks, x.Data...) {
			p.di("%s", t.linea())
		}
		if x.Max > 0 {
			p.di("Abiertos: %d de %d.", x.Open, x.Max)
		}
		if x.Next != nil && *x.Next != "" {
			p.di("Hay más: --cursor %s", linea(*x.Next))
		}
	})
}

// troncoRuta es /trunks/<nombre>; un nombre con barra (propuesta/3) va escapado.
func (p *peticion) troncoRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n := p.args[1]
	if n == "" || n == "." || n == ".." {
		return "", uso("Ese nombre de tronco no vale.")
	}
	return base + "/trunks/" + url.PathEscape(n), nil
}

// injertosVistos son los injertos que «tronco ver» nombra.
const injertosVistos = 20

func (p *peticion) troncoVer() error {
	ruta, err := p.troncoRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Trunk   troncoJSON `json:"trunk"`
		Pending []struct {
			From uint64 `json:"from"`
			To   uint64 `json:"to"`
		} `json:"pending"`
		PendingTo string `json:"pending_to"`
		Changes   []struct {
			Tx     uint64 `json:"tx"`
			Kind   string `json:"kind"`
			Agent  string `json:"agent"`
			Motive string `json:"motive"`
		} `json:"changes"`
		Truncated   bool `json:"truncated"`
		LastRelease *struct {
			Tag        string `json:"tag"`
			Tx         uint64 `json:"tx"`
			Unreleased uint64 `json:"unreleased"`
		} `json:"last_release"`
	}) {
		p.di("%s", x.Trunk.linea())
		if v := x.LastRelease; v != nil {
			p.di("Última versión: %s (%s@%s); cambios después sin publicar: %s", linea(v.Tag), linea(x.Trunk.Name), n10(v.Tx), n10(v.Unreleased))
		}
		if x.Trunk.State == "closed" {
			p.di("%s", partes(linea(x.Trunk.CloseWhy), linea(x.Trunk.GraftedTo)))
		}
		var faltan []string
		for _, g := range x.Pending {
			r := "@" + n10(g.From)
			if g.To > g.From {
				r += "..@" + n10(g.To)
			}
			faltan = append(faltan, r)
		}
		if len(faltan) > 0 {
			p.di("Sin llevar a %s: %s", linea(x.PendingTo), strings.Join(faltan, ", "))
		}
		llevados := 0
		for _, g := range x.Trunk.Grafts {
			if g.ToTrunk != x.Trunk.Name {
				continue
			}
			if llevados == 0 {
				p.di("Llevado aquí:")
			}
			if llevados++; llevados > injertosVistos {
				p.di("  y más (salen los %d últimos)", injertosVistos)
				break
			}
			de := linea(g.FromTrunk) + "@" + n10(g.FromTx)
			if g.FromTo > g.FromTx {
				de += "..@" + n10(g.FromTo)
			}
			con := ""
			if !g.Exact {
				con = p.tr("con ediciones")
			}
			p.di("  %s", partes(de+" → @"+n10(g.ToTx), con))
		}
		if !x.Trunk.Principal && x.Trunk.State != "closed" && x.Trunk.Origin != nil && x.Trunk.Origin.Trunk == "principal" {
			p.di("Lo de principal que no tiene: %s cambios %s --sin-llevar %s [--area program]", terminalid.Nombre, linea(p.args[0]), linea(x.Trunk.Name))
		}
		for _, c := range x.Changes {
			p.di("%s", partes(linea(x.Trunk.Name)+"@"+n10(c.Tx), linea(c.Agent), p.motivoCorto(c.Motive)))
		}
		if x.Truncated {
			p.di("Hay más: salen los %d últimos cambios. Todos: %s cambios %s --tronco %s", len(x.Changes), terminalid.Nombre, linea(p.args[0]), linea(x.Trunk.Name))
		}
	})
}

func (p *peticion) troncoCrear() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	proposito := strings.TrimSpace(p.valores["proposito"])
	if proposito == "" {
		return uso("Di para qué es con --proposito: queda en la historia.")
	}
	in := map[string]any{"name": p.args[1], "purpose": proposito, "origin": p.valores["desde"], "keep": p.marcas["conservar"]}
	return hecho(p, http.MethodPost, base+"/trunks", nil, in, func(t troncoJSON) {
		p.di("Creado el tronco %s. Para trabajar en él: jig start \"tarea\" --trunk %s", linea(t.Name), linea(t.Name))
		p.paraDeshacer("tronco cerrar", p.args[0], t.Name)
	})
}

func (p *peticion) troncoCerrar() error {
	ruta, err := p.troncoRuta()
	if err != nil {
		return err
	}
	in := map[string]any{"reason": p.valores["motivo"], "grafted_to": p.valores["injertado-en"]}
	return hecho(p, http.MethodPost, ruta+"/close", nil, in, func(t troncoJSON) {
		p.di("Cerrado el tronco %s. No se vuelve a abrir.", linea(t.Name))
	})
}

type versionDeTronco struct {
	Tag   string `json:"tag"`
	Draft bool   `json:"draft"`
}

func versionesDeTronco(in []versionDeTronco) string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		n := linea(v.Tag)
		if v.Draft {
			n += " (en preparación)"
		}
		out = append(out, n)
	}
	return strings.Join(out, ", ")
}

// cambioLlevar lleva un @N de principal al tronco de una versión. Sin --a dice a cuáles puede ir.
func (p *peticion) cambioLlevar() error {
	if strings.Contains(p.args[1], ",") {
		return p.cambiosLlevar()
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := p.cambioArg(1)
	if err != nil {
		return err
	}
	ruta := base + "/changes/" + n + "/graft"
	destino := strings.TrimSpace(p.valores["a"])
	motivo := strings.TrimSpace(p.valores["motivo"])
	ensayo, otraVez := p.marcas["ensayo"], p.marcas["otra-vez"]
	if destino == "" {
		if ensayo || otraVez || motivo != "" {
			return uso("Di a qué tronco con --a.")
		}
		return leer(p, ruta, nil, func(x struct {
			RevertedBy uint64 `json:"reverted_by"`
			Targets    []struct {
				Trunk     string            `json:"trunk"`
				Purpose   string            `json:"purpose"`
				Versions  []versionDeTronco `json:"versions"`
				As        uint64            `json:"as"`
				BornFrom  uint64            `json:"born_from"`
				BornTrunk string            `json:"born_trunk"`
				CameFrom  bool              `json:"came_from"`
				Undone    bool              `json:"undone"`
			} `json:"targets"`
			Without []versionDeTronco `json:"versions_without_trunk"`
		}) {
			if x.RevertedBy > 0 {
				p.di("Aviso: @%s se deshizo en principal con @%d.", n, x.RevertedBy)
			}
			if len(x.Targets) == 0 {
				p.di("No hay un tronco de versión abierto al que llevar @%s.", n)
			}
			for _, t := range x.Targets {
				estado := ""
				switch {
				case t.Undone:
					estado = p.tr("entró como @") + n10(t.As) + p.tr(" y allí se deshizo")
				case t.As > 0:
					estado = p.tr("ya está como @") + n10(t.As)
				case t.CameFrom:
					estado = p.tr("el cambio salió de aquí")
				case t.BornFrom > 0:
					estado = p.tr("ya lo trae desde que nació de ") + nacidoDe(t.BornTrunk) + "@" + n10(t.BornFrom)
				}
				p.di("%s", partes(linea(t.Trunk), versionesDeTronco(t.Versions), estado, linea(t.Purpose)))
			}
			if len(x.Without) > 0 {
				p.di("Versiones sin este cambio y sin tronco abierto: %s.", versionesDeTronco(x.Without))
			}
		})
	}
	if !ensayo && motivo == "" {
		return uso("Di por qué con --motivo (o mira antes con --ensayo, que no escribe nada).")
	}
	in := map[string]any{"trunk": destino, "motive": motivo, "dry_run": ensayo}
	if otraVez {
		in["again"] = true
	}
	return hecho(p, http.MethodPost, ruta, nil, in, func(x struct {
		Tx              uint64 `json:"tx"`
		Already         bool   `json:"already"`
		PendingApproval bool   `json:"pending_approval"`
		Approval        string `json:"approval"`
		BornFrom        uint64 `json:"born_from"`
		BornTrunk       string `json:"born_trunk"`
		CameFrom        bool   `json:"came_from"`
		Undone          bool   `json:"undone"`
		Nothing         bool   `json:"nothing_to_graft"`
		Clean           bool   `json:"clean"`
		Conflicts       []struct {
			Path string `json:"path"`
			Why  string `json:"why"`
		} `json:"conflicts"`
		Zones   []string `json:"zones"`
		Blocked string   `json:"blocked"`
		Next    string   `json:"next"`
	}) {
		t := linea(destino)
		switch {
		case x.Undone:
			p.di("@%s entró en %s como @%d y allí se deshizo. Para repetirlo, la misma orden con --otra-vez.", n, t, x.Tx)
		case x.CameFrom:
			p.di("@%s llegó a principal desde %s. No hay nada que llevar.", n, t)
		case x.BornFrom > 0:
			p.di("%s nació de %s@%d, que ya incluye @%s. No hay nada que llevar.", t, nacidoDe(x.BornTrunk), x.BornFrom, n)
		case x.PendingApproval:
			p.marcas["esperando"] = true // con varios, los siguientes no se intentan
			p.di("@%s espera la aprobación %s en %s por una zona protegida y aún no entró.", n, linea(x.Approval), t)
			if x.Next != "" {
				p.di("%s", linea(x.Next))
			}
		case x.Already:
			p.di("@%s ya está en %s como @%d. No se aplicó otra vez.", n, t, x.Tx)
		case x.Nothing:
			p.di("%s ya tiene lo que hace @%s. No hay nada que llevar.", t, n)
		case ensayo && !x.Clean:
			p.di("@%s choca con %s. No se escribió nada. Archivos:", n, t)
			for _, c := range x.Conflicts {
				p.di("  %s", partes(linea(c.Path), linea(c.Why)))
			}
			p.di("Para resolverlo desde una máquina:")
			p.cuerpo(x.Next)
		case ensayo:
			p.di("@%s entra en %s sin chocar. No se escribió nada.", n, t)
			if len(x.Zones) > 0 {
				p.di("Toca una zona protegida (%s): quedaría esperando aprobación.", linea(strings.Join(x.Zones, ", ")))
			}
			if x.Blocked != "" {
				p.di("Ahora no se puede: %s", linea(x.Blocked))
			}
		default:
			p.di("@%s entró en %s como %s@%d.", n, t, t, x.Tx)
		}
	})
}

// nacidoDe nombra el tronco del que nació otro; vacío es principal.
func nacidoDe(tronco string) string {
	if tronco == "" {
		return "principal"
	}
	return linea(tronco)
}

// cambiosLlevar lleva varios @N al mismo tronco, uno tras otro y en el orden en que entraron en principal. Se para en el primero
// que falle (los siguientes pueden depender de él) o que quede esperando aprobación. Cada uno queda como un cambio aparte.
func (p *peticion) cambiosLlevar() error {
	if strings.TrimSpace(p.valores["a"]) == "" {
		return uso("Con varios cambios di a qué tronco con --a.")
	}
	if p.json() {
		return uso("--json va con un solo cambio.")
	}
	var lista []uint64
	for _, v := range strings.Split(p.args[1], ",") {
		n, err := numero(strings.TrimPrefix(strings.TrimSpace(v), "@"), "El cambio")
		if err != nil {
			return err
		}
		lista = append(lista, n)
	}
	slices.Sort(lista)
	lista = slices.Compact(lista)
	pedidos := p.args[1]
	defer func() { p.args[1] = pedidos }()
	for i, n := range lista {
		p.args[1] = n10(n)
		err := p.cambioLlevar()
		if err == nil && !p.marcas["esperando"] {
			continue
		}
		if resto := lista[i+1:]; len(resto) > 0 {
			quedan := make([]string, len(resto))
			for k, x := range resto {
				quedan[k] = "@" + n10(x)
			}
			p.di("Me paré en @%s. Sin intentar: %s.", n10(n), strings.Join(quedan, ", "))
		}
		return err
	}
	if p.marcas["ensayo"] {
		p.di("Cada ensayo es por separado: no cuenta con los anteriores de la lista.")
	}
	return nil
}
