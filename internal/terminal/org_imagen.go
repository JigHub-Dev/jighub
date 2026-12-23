package terminal

// La imagen de una organización: PUT y DELETE /api/v1/orgs/{org}/image.

import (
	"encoding/base64"
	"net/http"
)

const pideOrgPagina = "Pide marcar «página de organizaciones» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien\nresponde por el agente) seas dueño."

var (
	ordenOrgImagen = orden{ruta: "organizacion imagen", args: "<organización> <archivo>", n: 2, hacer: (*peticion).organizacionImagen,
		ayuda: "Pone la imagen de una organización (JPG, PNG, WebP o GIF de hasta 5 MB; se recorta al centro). " + pideOrgPagina}
	ordenOrgImagenQuitar = orden{ruta: "organizacion imagen-quitar", args: "<organización>", n: 1, hacer: (*peticion).organizacionImagenQuitar,
		ayuda: "Quita la imagen de una organización: vuelven las iniciales. " + pideOrgPagina}
)

func (p *peticion) organizacionImagen() error {
	ruta, err := p.rutaOrg("/image")
	if err != nil {
		return err
	}
	datos, _, err := leerParaSubir(p.args[1], maxFoto)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]string{"content_base64": base64.StdEncoding.EncodeToString(datos)},
		func(x struct {
			ImageURL string `json:"image_url"`
		}) {
			p.di("Imagen guardada: %s", linea(x.ImageURL))
		})
}

func (p *peticion) organizacionImagenQuitar() error {
	ruta, err := p.rutaOrg("/image")
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Imagen quitada.") })
}
