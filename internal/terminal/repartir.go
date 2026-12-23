package terminal

// «propuesta repartir»: una propuesta grande en varias pequeñas, por grupos de archivos. Sin grupos, enseña los archivos.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

type grupoDeReparto struct {
	Title string   `json:"title"`
	Body  string   `json:"body,omitempty"`
	Paths []string `json:"paths"`
}

type archivosDeReparto struct {
	Version   int `json:"version"`
	MaxGroups int `json:"max_groups"`
	MaxChain  int `json:"max_chain"`
	Files     []struct {
		Path    string `json:"path"`
		OldPath string `json:"old_path"`
		Op      string `json:"op"`
		Added   int    `json:"added"`
		Removed int    `json:"removed"`
		Size    int64  `json:"size"`
	} `json:"files"`
}

// gruposDeTexto lee --grupo: «Título: ruta,ruta», y varios separados por «;».
func gruposDeTexto(s string) ([]grupoDeReparto, error) {
	var out []grupoDeReparto
	for _, uno := range strings.Split(s, ";") {
		if strings.TrimSpace(uno) == "" {
			continue
		}
		corte := strings.LastIndex(uno, ":")
		if corte < 0 {
			return nil, uso("--grupo se escribe «Título: ruta,ruta» (varios, separados por «;»).")
		}
		g := grupoDeReparto{Title: strings.TrimSpace(uno[:corte])}
		for _, ruta := range strings.Split(uno[corte+1:], ",") {
			if ruta = strings.TrimSpace(ruta); ruta != "" {
				g.Paths = append(g.Paths, ruta)
			}
		}
		if g.Title == "" || len(g.Paths) == 0 {
			return nil, uso("A cada grupo de --grupo le hacen falta un título y al menos una ruta.")
		}
		out = append(out, g)
	}
	if len(out) == 0 {
		return nil, uso("--grupo está vacío.")
	}
	return out, nil
}

// grupos son los de --grupos (un archivo JSON) o los de --grupo.
func (p *peticion) grupos() ([]grupoDeReparto, error) {
	texto, suelto := p.valores["grupo"]
	ruta, deArchivo := p.valores["grupos"]
	switch {
	case suelto && deArchivo:
		return nil, uso("Usa --grupo o --grupos, no los dos.")
	case suelto:
		return gruposDeTexto(texto)
	}
	raw, err := p.leerArchivo(ruta, maxTexto)
	if err != nil {
		return nil, err
	}
	var out []grupoDeReparto
	if json.Unmarshal([]byte(raw), &out) != nil || len(out) == 0 {
		return nil, uso(`--grupos es un archivo JSON como [{"title":"...","body":"...","paths":["a.go","docs/"]}].`)
	}
	return out, nil
}

func (p *peticion) propuestaRepartir() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	ruta += "/split"
	_, suelto := p.valores["grupo"]
	_, deArchivo := p.valores["grupos"]
	if !suelto && !deArchivo {
		if p.valores["de"] != "" || p.marcas["encadenadas"] {
			return uso("Faltan los grupos: --grupos ARCHIVO o --grupo «Título: ruta,ruta».")
		}
		return leer(p, ruta, nil, func(x archivosDeReparto) {
			p.di("Versión %d: %d archivos. Hasta %d grupos; encadenadas caben %d.", x.Version, len(x.Files), x.MaxGroups, x.MaxChain)
			for _, f := range x.Files {
				antes := ""
				if f.OldPath != "" {
					antes = " (antes " + linea(f.OldPath) + ")"
				}
				p.di("  %s%s · %s +%d −%d, %d bytes", linea(f.Path), antes, linea(f.Op), f.Added, f.Removed, f.Size)
			}
			p.di("Para repartirla: añade --de %d y --grupos ARCHIVO o --grupo «Título: ruta,ruta».", x.Version)
		})
	}
	de, err := p.versionDeAPartir()
	if err != nil {
		return err
	}
	grupos, err := p.grupos()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"version": de, "groups": grupos}
	if p.marcas["encadenadas"] {
		cuerpo["chained"] = true
	}
	type reparto struct {
		Proposal  propuesta   `json:"proposal"`
		Into      []propuesta `json:"into"`
		Remaining []string    `json:"remaining"`
		Closed    bool        `json:"closed"`
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x reparto) {
		var nuevas []string
		for _, n := range x.Into {
			nuevas = append(nuevas, "#"+strconv.Itoa(n.Number))
		}
		p.di("Propuesta #%d repartida en %s.", x.Proposal.Number, strings.Join(nuevas, ", "))
		for _, n := range x.Into {
			p.di("  #%d %s (%d archivos)", n.Number, linea(n.Title), n.Files)
		}
		if x.Closed {
			p.di("La #%d quedó vacía y se cerró.", x.Proposal.Number)
			return
		}
		p.di("Se quedan en #%d, versión %d:", x.Proposal.Number, x.Proposal.Version)
		for _, r := range x.Remaining {
			p.di("  %s", linea(r))
		}
	})
}
