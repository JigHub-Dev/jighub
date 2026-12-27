package terminal

// «jh intentado»: qué se intentó y no funcionó en un proyecto, antes de repetirlo (GET …/attempts).

import (
	"net/url"
	"strings"
	"time"
)

const maxRutasIntentadas = 20

func ordenesIntentos() []orden {
	return []orden{
		{ruta: "intentado", args: "<org/proyecto> [ruta]...", opts: "[--tema TEXTO] [--tronco T] [--limite N]", n: 1, mas: maxRutasIntentadas, valores: []string{"tema", "tronco", "limite"}, hacer: (*peticion).intentado,
			ayuda: "Qué se intentó y no funcionó: cambios revertidos o señalados por el verificador, propuestas cerradas sin unir e issues de la cola\ndevueltos sin terminar, con el motivo y lo que entró después. Las rutas (archivos, no carpetas) lo acotan; --tema, a lo que lleve\ntodas esas palabras (pocas: con una que falte no sale). Sin nada, lo último de todo el proyecto (20; con --limite, hasta 40). --tronco mira lo señalado en el de una versión.\nEjemplo: jh intentado acme/api internal/cache.go --tema memoria"},
	}
}

var clasesDeIntento = map[string]string{"reverted": "Revertido", "held": "Señalado sin revertir", "rejected": "Propuesta cerrada sin unir",
	"released": "Issue devuelto sin terminar"}

func (p *peticion) intentado() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	for _, ruta := range p.args[1:] {
		q.Add("path", ruta)
	}
	if v := p.valores["tema"]; v != "" {
		q.Set("q", v)
	}
	p.troncoLeido(q)
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return err
		}
		q.Set("limit", n10(n))
	}
	return leer(p, base+"/attempts", q, func(x struct {
		Attempts []struct {
			Kind   string    `json:"kind"`
			Ref    string    `json:"ref"`
			Title  string    `json:"title"`
			Reason string    `json:"reason"`
			Author string    `json:"author"`
			Date   time.Time `json:"date"`
			Paths  []string  `json:"paths"`
		} `json:"attempts"`
	}) {
		if len(x.Attempts) == 0 {
			p.di("Nada revertido, señalado, cerrado sin unir ni devuelto que puedas ver con eso.")
			if len(strings.Fields(p.valores["tema"])) > 1 {
				p.di("  --tema pide todas las palabras: prueba con menos.")
			}
			if len(p.args) > 1 {
				p.di("  Las rutas son archivos enteros, no carpetas.")
			}
		}
		for _, a := range x.Attempts {
			p.di("%s", partes(p.tr(clasesDeIntento[a.Kind]), linea(a.Ref), fecha(a.Date), linea(a.Author), linea(a.Title)))
			p.cuerpo(a.Reason)
			if len(a.Paths) > 0 {
				p.di("  en %s", linea(strings.Join(a.Paths, ", ")))
			}
		}
	})
}
