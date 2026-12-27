package terminal

// «Para después» desde la terminal: guardar discusiones y páginas de la wiki y ver la lista propia.

import (
	"net/http"
	"net/url"
	"strconv"
)

func ordenesParaDespues() []orden {
	return []orden{
		{ruta: "para-despues", hacer: (*peticion).paraDespues,
			ayuda: "Las discusiones y páginas de la wiki que guardaste para leerlas luego."},
		{ruta: "para-despues discusion", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).paraDespuesDiscusion,
			ayuda: "Guarda una discusión en tu lista privada."},
		{ruta: "para-despues olvidar-discusion", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).paraDespuesOlvidarDiscusion,
			ayuda: "La saca de tu lista."},
		{ruta: "para-despues olvidar-pagina", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paraDespuesOlvidarPagina,
			ayuda: "Saca una página de la wiki de tu lista."},
		{ruta: "para-despues pagina", args: "<org/proyecto> <página>", n: 2, hacer: (*peticion).paraDespuesPagina,
			ayuda: "Guarda una página de la wiki en tu lista privada."},
	}
}

func (p *peticion) paraDespuesDiscusion() error {
	return p.paraDespuesDeDiscusion(http.MethodPut, p.tr("Guardada para después."))
}

func (p *peticion) paraDespuesOlvidarDiscusion() error {
	return p.paraDespuesDeDiscusion(http.MethodDelete, p.tr("Quitada de tu lista."))
}

func (p *peticion) paraDespuesPagina() error {
	return p.paraDespuesDePagina(http.MethodPut, p.tr("Guardada para después."))
}

func (p *peticion) paraDespuesOlvidarPagina() error {
	return p.paraDespuesDePagina(http.MethodDelete, p.tr("Quitada de tu lista."))
}

func (p *peticion) paraDespuesDeDiscusion(metodo, dicho string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := p.numeroArg(1)
	if err != nil {
		return err
	}
	return hecho(p, metodo, base+"/discussions/"+n+"/save-for-later", nil, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) paraDespuesDePagina(metodo, dicho string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	pagina := p.args[1]
	if pagina == "" || pagina == "." || pagina == ".." {
		return uso("Di la dirección de la página.")
	}
	return hecho(p, metodo, base+"/wiki/pages/"+url.PathEscape(pagina)+"/save-for-later", nil, nil, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) paraDespues() error {
	return leer(p, "/api/v1/user/saved-for-later", nil, func(d struct {
		Data []struct {
			Project string `json:"project"`
			Kind    string `json:"kind"`
			Number  int    `json:"number"`
			Page    string `json:"page"`
			Title   string `json:"title"`
		} `json:"data"`
	}) {
		if len(d.Data) == 0 {
			p.di("No tienes nada guardado para después.")
		}
		for _, x := range d.Data {
			que := p.tr("discusión ") + strconv.Itoa(x.Number)
			if x.Kind == "wiki" {
				que = "wiki " + linea(x.Page)
			}
			p.di("%s", partes(linea(x.Project), que, linea(x.Title)))
		}
	})
}
