package terminal

// Dos cosas de un issue que se hacían solo en la web: subirle una imagen y sacar un sub-issue de una casilla.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

func ordenesIssueExtras() []orden {
	return []orden{
		{ruta: "issue imagen", args: "<org/proyecto> <archivo>", n: 2, hacer: (*peticion).issueImagen,
			ayuda: "Sube una imagen (JPG, PNG, WebP o GIF de hasta 4 MB) y da el texto que la enseña: se publica al escribirlo en un issue o en un\ncomentario del proyecto; si no, se borra en un día. Solo si la instalación lo tiene activado."},
		{ruta: "issue repartir", args: "<org/proyecto> <número> <archivo.json|->", n: 3, hacer: (*peticion).issueRepartir,
			ayuda: "Reparte un issue abierto en sub-issues, todo o nada: {\"tasks\": [{\"id\": \"a\", \"title\": \"…\", \"body\": \"…\", \"blocked_by\": []}]}.\nCada tarea admite lo mismo que en «issue plan» y heredan el hito del issue. Pide hacer triaje. La cola no reparte el padre mientras\nsus tareas estén en ella o las tenga otro. Repetir el mismo archivo tras un corte no lo duplica."},
		{ruta: "issue criterios", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).issueCriterios,
			ayuda: "Las casillas de la descripción (criterios de aceptación), cuáles están hechas y la marca del texto."},
		{ruta: "issue marcar", args: "<org/proyecto> <número> <casilla>", opts: "[--quitar] [--visto M]", n: 3, valores: []string{"visto"}, marcas: []string{"quitar"}, hacer: (*peticion).issueMarcar,
			ayuda: "Marca como hecha una casilla de la descripción (la primera es la 1); con --quitar la desmarca. No crea ningún issue: eso es\n«issue casilla». --visto es la marca que enseñan «issue criterios» e «issue ver»: sin ella se marca la que haya ahora en ese número. Pide ser su autor o hacer triaje; no saca el issue de la cola."},
		{ruta: "issue casilla", args: "<org/proyecto> <número> <casilla>", opts: "--visto M", n: 3, valores: []string{"visto"}, hacer: (*peticion).issueCasilla,
			ayuda: "Convierte en sub-issue una casilla de la descripción (la primera es la 1). No la marca como hecha: eso es «issue marcar».\n--visto es la marca que enseñan «issue ver» e «issue criterios»: si el texto ya es otro, no se hace nada."},
	}
}

func (p *peticion) issueImagen() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, _, err := leerParaSubir(p.args[1], maxImagen)
	if err != nil {
		return err
	}
	in := map[string]string{"content_base64": base64.StdEncoding.EncodeToString(datos)}
	err = hecho(p, http.MethodPost, base+"/issue-images", nil, in, func(x struct {
		Markdown string `json:"markdown"`
	}) {
		p.di("Imagen subida. Para que se vea, escribe esto en un issue o en un comentario:")
		p.di("%s", linea(x.Markdown))
	})
	// Con las imágenes apagadas la ruta no existe: decirlo, en vez de «no existe la ruta».
	if f := (*falla)(nil); errors.As(err, &f) && f.salida == salidaNoExiste && (strings.Contains(f.Error(), "ruta de la API") || strings.Contains(f.Error(), "API route")) {
		return fallo(salidaNoExiste, "Esta instalación no tiene activadas las imágenes en los issues.")
	}
	return err
}

type criterios struct {
	Number      int    `json:"number"`
	TextVersion string `json:"text_version"`
	Done        int    `json:"done"`
	Total       int    `json:"total"`
	Truncated   bool   `json:"truncated"`
	Tasks       []struct {
		Task     int    `json:"task"`
		Checked  bool   `json:"checked"`
		Title    string `json:"title"`
		SubIssue int    `json:"sub_issue"`
	} `json:"tasks"`
}

func (p *peticion) diCriterios(c criterios) {
	if c.Total == 0 {
		p.di("No tiene casillas en la descripción.")
		return
	}
	p.di("%d de %d hechos. Marca del texto: %s", c.Done, c.Total, linea(c.TextVersion))
	for _, t := range c.Tasks {
		box, mas := "[ ]", ""
		if t.Checked {
			box = "[x]"
		}
		if t.SubIssue > 0 {
			mas = " (sub-issue #" + strconv.Itoa(t.SubIssue) + ")"
		}
		p.di("  %d. %s %s%s", t.Task, box, linea(t.Title), mas)
	}
	if c.Truncated {
		p.di("Hay más casillas de las que caben.")
	}
}

func (p *peticion) issueCriterios() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta+"/tasks", nil, p.diCriterios)
}

func (p *peticion) issueMarcar() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	n, err := numero(p.args[2], "La casilla")
	if err != nil {
		return err
	}
	in := map[string]any{"checked": !p.marcas["quitar"]}
	if v := p.valores["visto"]; v != "" {
		in["text_version"] = v
	} else {
		datos, err := p.enviar(http.MethodGet, ruta+"/tasks", nil, nil, nil)
		if err != nil {
			return err
		}
		var antes criterios
		if err := json.Unmarshal(datos, &antes); err != nil {
			return err
		}
		i := slices.IndexFunc(antes.Tasks, func(t struct {
			Task     int    `json:"task"`
			Checked  bool   `json:"checked"`
			Title    string `json:"title"`
			SubIssue int    `json:"sub_issue"`
		}) bool {
			return t.Task == int(n)
		})
		if i < 0 || antes.Tasks[i].Title == "" {
			in["text_version"] = antes.TextVersion
		} else {
			in["title"] = antes.Tasks[i].Title
		}
	}
	return hecho(p, http.MethodPatch, ruta+"/tasks/"+strconv.FormatUint(n, 10), nil, in, p.diCriterios)
}

func (p *peticion) issueCasilla() error {
	ruta, err := p.issueRuta()
	if err != nil {
		return err
	}
	n, err := numero(p.args[2], "La casilla")
	if err != nil {
		return err
	}
	if p.valores["visto"] == "" {
		return uso("Falta --visto: la marca del texto que leíste (la enseña «issue ver»).")
	}
	in := map[string]string{"text_version": p.valores["visto"]}
	return hecho(p, http.MethodPost, ruta+"/tasks/"+strconv.FormatUint(n, 10)+"/sub-issue", nil, in, func(i issue) {
		p.di("Creado el sub-issue #%d: %s", i.Number, linea(i.Title))
		if i.URL != "" {
			p.di("%s", linea(i.URL))
		}
	})
}
