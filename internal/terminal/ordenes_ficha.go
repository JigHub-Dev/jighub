package terminal

// «ficha»: lo que hace falta para empezar a trabajar en un proyecto (GET …/card).

import (
	"net/url"
	"strconv"
	"strings"
)

func ordenesFicha() []orden {
	return []orden{
		{ruta: "ficha", args: "<org/proyecto>", opts: "[--cambio @N]", n: 1, valores: []string{"cambio"}, hacer: (*peticion).ficha,
			ayuda: "La ficha del proyecto: carpetas, lenguajes, guías, licencia, cómo probar, responsables y zonas protegidas.\njh no ejecuta esas órdenes: son del proyecto, míralas antes de correrlas."},
	}
}

func (p *peticion) ficha() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/card", q, func(x struct {
		Org        string `json:"org"`
		Project    string `json:"project"`
		Visibility string `json:"visibility"`
		Tx         uint64 `json:"tx"`
		Files      int    `json:"files"`
		Languages  []struct {
			Name    string  `json:"name"`
			Percent float64 `json:"percent"`
		} `json:"languages"`
		Dirs []struct {
			Path     string `json:"path"`
			Files    int    `json:"files"`
			Language string `json:"language"`
			External bool   `json:"external"`
		} `json:"dirs"`
		Guides  []string `json:"guides"`
		License *struct {
			File  string `json:"file"`
			Label string `json:"label"`
		} `json:"license"`
		OtherLicenses []struct {
			File  string `json:"file"`
			Label string `json:"label"`
		} `json:"other_licenses"`
		Commands []struct {
			Kind     string `json:"kind"`
			Run      string `json:"run"`
			From     string `json:"from"`
			Declared bool   `json:"declared"`
		} `json:"commands"`
		Truncated bool `json:"truncated"`
		Owners    []struct {
			Pattern string   `json:"pattern"`
			Owners  []string `json:"owners"`
		} `json:"owner_rules"`
		OwnersTruncated bool `json:"owner_rules_truncated"`
		Zones           []struct {
			Name  string   `json:"name"`
			Paths []string `json:"paths"`
		} `json:"protected_zones"`
		ZonesUnknown bool `json:"zones_unknown"`
	}) {
		p.di("%s", partes(linea(x.Org)+"/"+linea(x.Project), p.enClaroVisibilidad(x.Visibility), "@"+n10(x.Tx), n10(uint64(x.Files))+" archivos"))
		if x.License != nil {
			p.di("Licencia: %s (%s)", linea(x.License.Label), linea(x.License.File))
		}
		for _, l := range x.OtherLicenses {
			p.di("Licencia en una subcarpeta: %s (%s)", linea(l.Label), linea(l.File))
		}
		if len(x.Languages) > 0 {
			l := make([]string, len(x.Languages))
			for i, v := range x.Languages {
				l[i] = linea(v.Name) + " " + strconv.FormatFloat(v.Percent, 'f', -1, 64) + " %"
			}
			p.di("Lenguajes: %s", strings.Join(l, ", "))
		}
		if len(x.Guides) > 0 {
			p.di("\nLéelo antes de tocar nada:")
			for _, g := range x.Guides {
				p.di("  %s", linea(g))
			}
		}
		if len(x.Commands) > 0 {
			p.di("\nProbar y construir:")
			for _, c := range x.Commands {
				como := p.tr("deducido de ") + linea(c.From)
				if c.Declared {
					como = p.tr("declarado en jig.toml")
				}
				p.di("  %s: %s (%s)", linea(c.Kind), linea(c.Run), como)
			}
		}
		if len(x.Dirs) > 0 {
			p.di("\nCarpetas:")
			for _, d := range x.Dirs {
				extra := ""
				if d.Language != "" {
					extra = ", " + linea(d.Language)
				}
				if d.External {
					extra += ", dependencias o generado"
				}
				if d.Files == 1 {
					p.di("  %s/ (1 archivo%s)", linea(d.Path), extra)
				} else {
					p.di("  %s/ (%d archivos%s)", linea(d.Path), d.Files, extra)
				}
			}
		}
		if len(x.Owners) > 0 {
			p.di("\nResponsables (CODEOWNERS, gana la última regla que alcanza la ruta):")
			for _, o := range x.Owners {
				quien := p.tr("sin responsable")
				if len(o.Owners) > 0 {
					quien = "@" + strings.Join(o.Owners, " @")
				}
				p.di("  %s: %s", linea(o.Pattern), linea(quien))
			}
			if x.OwnersTruncated {
				p.di("  Hay más reglas: todas en CODEOWNERS.")
			}
		}
		if len(x.Zones) > 0 {
			p.di("\nZonas protegidas:")
			for _, z := range x.Zones {
				p.di("  %s: %s", linea(z.Name), linea(strings.Join(z.Paths, ", ")))
			}
		} else if x.ZonesUnknown {
			p.di("\nNo se pudo saber si hay zonas protegidas.")
		}
		if x.Truncated {
			p.di("Las listas van recortadas: el proyecto es grande.")
		}
		p.di("\nPara empezar a trabajar: jh proyecto primeros-pasos %s/%s", linea(x.Org), linea(x.Project))
	})
}
