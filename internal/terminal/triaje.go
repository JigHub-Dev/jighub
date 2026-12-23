package terminal

// La cola de triaje de un proyecto: tres búsquedas de la lista de issues (GET …/issues?q=), juntas. Solo sale lo que quien
// mira puede leer.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"jighub/internal/terminalid"
)

var ordenTriaje = orden{ruta: "triaje", args: "<org/proyecto>", opts: "[--incluir sin-responsable,sin-hito]", n: 1, valores: []string{"incluir"}, hacer: (*peticion).triaje,
	ayuda: "Lo que hay por atender en los issues abiertos: sin responder, con respuesta nueva de quien lo abrió y sin etiquetas,\nlo más antiguo primero. --incluir añade los que no tienen responsable o hito. Verlo lo puede quien lee los issues; atenderlos\n(etiquetar, asignar, poner hito, cerrar lo ajeno) pide hacer triaje. Las mismas búsquedas valen en «issues --buscar»."}

// colaDeTriaje es una búsqueda del triaje; la clave sale en --json.
type colaDeTriaje struct{ clave, titulo, q string }

var colasDeTriaje = []colaDeTriaje{
	{"unanswered", "Sin responder", "is:open sin:respuesta orden:antiguos"},
	{"author_replied", "Quien lo abrió volvió a escribir", "is:open respuesta:del-autor orden:antiguos"},
	{"unlabeled", "Sin etiquetas", "is:open no:etiqueta orden:antiguos"},
}

// colasQueSePiden solo salen con --incluir, por su nombre y en este orden.
var colasQueSePiden = []struct {
	nombre string
	cola   colaDeTriaje
}{
	{"sin-responsable", colaDeTriaje{"unassigned", "Sin responsable", "is:open sin:responsable orden:antiguos"}},
	{"sin-hito", colaDeTriaje{"no_milestone", "Sin hito", "is:open sin:hito orden:antiguos"}},
}

// colasPedidas son las de siempre más las de --incluir.
func (p *peticion) colasPedidas() ([]colaDeTriaje, error) {
	colas := slices.Clone(colasDeTriaje)
	v, hay := p.valores["incluir"]
	if !hay {
		return colas, nil
	}
	pedidas := strings.Split(v, ",")
	for i := range pedidas {
		pedidas[i] = strings.TrimSpace(pedidas[i])
	}
	for _, x := range pedidas {
		if x != "sin-responsable" && x != "sin-hito" {
			return nil, uso("--incluir admite sin-responsable y sin-hito, separados por comas.")
		}
	}
	for _, c := range colasQueSePiden {
		if slices.Contains(pedidas, c.nombre) {
			colas = append(colas, c.cola)
		}
	}
	return colas, nil
}

func (p *peticion) triaje() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	colas, err := p.colasPedidas()
	if err != nil {
		return err
	}
	crudas := map[string]json.RawMessage{}
	paginas := make([]pagina[issue], len(colas))
	for i, c := range colas {
		datos, err := p.api(http.MethodGet, base+"/issues", url.Values{"q": {c.q}, "limit": {"10"}}, nil)
		if err != nil {
			return err
		}
		if json.Unmarshal(datos, &paginas[i]) != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		crudas[c.clave] = datos
	}
	juntas, err := json.Marshal(crudas)
	if err != nil {
		return fallo(salidaServidor, err.Error())
	}
	return pintarRespuesta(p, juntas, func(struct{}) {
		for i, c := range colas {
			p.di("%s:", c.titulo)
			if len(paginas[i].Data) == 0 {
				p.di("  Nada.")
			}
			for _, x := range paginas[i].Data {
				p.issueLinea(x)
			}
			if n := paginas[i].NextCursor; n != nil && *n != "" {
				p.di("  Hay más: %s issues %s --buscar '%s'", terminalid.Nombre, p.args[0], c.q)
			}
		}
	})
}
