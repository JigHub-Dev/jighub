package terminal

// ---- topes de abiertos de toda la organización (internal/api/moderacion_topes_org.go) ----

import (
	"net/http"
	"strconv"
)

func ordenesTopesOrg() []orden {
	return []orden{
		{ruta: "organizacion topes", args: "<organización>", opts: "[--issues N] [--propuestas N] [--discusiones N]", n: 1,
			valores: []string{"issues", "propuestas", "discusiones"}, hacer: (*peticion).orgTopes,
			ayuda: "Cuántos issues, propuestas y discusiones puede tener abiertos a la vez, entre todos sus proyectos, quien no es del proyecto\n(0: sin tope). Se suman a los de cada proyecto. Sin opciones, enseña los que hay; cambiarlos es de una persona que la dirige.\n" + pideOrgDefaults},
	}
}

func (p *peticion) orgTopes() error {
	base, err := p.orgBase()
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
	return leer(p, base+"/moderation/open-caps", nil, p.pintarTopes)
}
