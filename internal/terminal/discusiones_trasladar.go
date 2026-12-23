package terminal

// jh discusion trasladar: llevar una discusión a otro proyecto de la organización. Es de quien mantiene los dos.

import (
	"net/http"
	"strings"
)

var ordenDiscusionTrasladar = orden{ruta: "discusion trasladar", args: "<org/proyecto> <número> <destino>", opts: "[--categoria C] [--publicar]", n: 3,
	valores: []string{"categoria"}, marcas: []string{"publicar"}, hacer: (*peticion).discusionTrasladar,
	ayuda: "Traslada una discusión a otro proyecto de la organización, con sus respuestas; la dirección anterior lleva a la nueva. No se puede\ndeshacer. --publicar: aceptas que un destino que lo lee más gente vea todo lo escrito. Solo quien mantiene los dos."}

type llevadaJSON struct {
	Project string `json:"project"`
	Number  int    `json:"number"`
}

type trasladoJSON struct {
	Org        string   `json:"org"`
	Project    string   `json:"project"`
	Number     int      `json:"number"`
	URL        string   `json:"url"`
	Comments   int      `json:"carried_comments"`
	LostLabels []string `json:"lost_labels"`
	AnswerLost bool     `json:"answer_lost"`
}

func (p *peticion) discusionTrasladar() error {
	ruta, err := p.discusionRuta()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"project": p.args[2], "category": p.valores["categoria"], "confirm_visibility": p.marcas["publicar"]}
	return hecho(p, http.MethodPost, ruta+"/transfer", nil, cuerpo, func(t trasladoJSON) {
		p.di("Trasladada a %s/%s como la discusión #%d (%d respuestas). %s", linea(t.Org), linea(t.Project), t.Number, t.Comments, linea(t.URL))
		if len(t.LostLabels) > 0 {
			p.di("El destino no tiene estas etiquetas: %s", linea(strings.Join(t.LostLabels, ", ")))
		}
		if t.AnswerLost {
			p.di("La respuesta marcada estaba oculta o borrada y no pasó.")
		}
	})
}
