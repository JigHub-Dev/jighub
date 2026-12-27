package terminal

// Dependencias y sub-issues con issues de otros proyectos de la misma organización. Quién puede lo decide el servidor.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type relacionFuera struct {
	Relation string `json:"relation"`
	Project  string `json:"project"`
	issueRef
}

type padreAnterior struct {
	Project    string `json:"project"`
	ReplacedBy string `json:"replaced_by"`
	ReplacedAt string `json:"replaced_at"`
	Removed    bool   `json:"removed"`
	issueRef
}

type bloqueadorAnterior struct {
	Project   string `json:"project"`
	RemovedBy string `json:"removed_by"`
	RemovedAt string `json:"removed_at"`
	issueRef
}

// relacionesFuera escribe las relaciones con otros proyectos.
func (p *peticion) relacionesFuera(rs []relacionFuera) {
	for _, r := range rs {
		que := p.tr("Lo bloquea")
		switch r.Relation {
		case "blocks":
			que = p.tr("Bloquea a")
		case "parent":
			que = p.tr("Sub-issue de")
		case "sub_issue":
			que = p.tr("Sub-issue suyo:")
		}
		p.di("%s %s#%d (%s): %s", que, linea(r.Project), r.Number, p.enClaro(r.State), linea(r.Title))
	}
}

// issueRelacion: «issue relacion <org/proyecto> <número> <bloqueado-por|bloquea|padre|sub-issue> <proyecto#número> [--quitar]».
func (p *peticion) issueRelacion() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	rel := ""
	switch p.args[2] {
	case "bloqueado-por":
		rel = "blocked_by"
	case "bloquea":
		rel = "blocks"
	case "padre":
		rel = "parent"
	case "sub-issue":
		rel = "sub_issue"
	default:
		return uso("La relación es bloqueado-por, bloquea, padre o sub-issue.")
	}
	otro, num, ok := strings.Cut(p.args[3], "#")
	// El proyecto puede venir como «org/proyecto»: solo si es la misma organización.
	if org, resto, largo := strings.Cut(otro, "/"); largo {
		propia, _, _ := strings.Cut(p.args[0], "/")
		if org != propia {
			return uso("Entre organizaciones solo se cita: el otro issue tiene que ser de " + linea(propia) + ".")
		}
		otro = resto
	}
	if !ok || otro == "" {
		return uso("El otro issue se escribe proyecto#número, por ejemplo api#12.")
	}
	n, err := numero(num, "El número del otro issue")
	if err != nil {
		return err
	}
	pintar := func(r struct {
		Relations []relacionFuera `json:"project_relations"`
	}) {
		if len(r.Relations) == 0 {
			p.di("Guardado. No quedan relaciones con otros proyectos que puedas ver.")
			return
		}
		p.di("Guardado. Relaciones con otros proyectos:")
		p.relacionesFuera(r.Relations)
	}
	if p.marcas["quitar"] {
		return hecho(p, http.MethodDelete, ruta+"/project-relations/"+rel+"/"+url.PathEscape(otro)+"/"+strconv.FormatUint(n, 10), nil, nil, pintar)
	}
	return hecho(p, http.MethodPost, ruta+"/project-relations", nil, map[string]any{"relation": rel, "project": otro, "number": n}, pintar)
}
