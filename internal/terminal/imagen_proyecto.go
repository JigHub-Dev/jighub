package terminal

import (
	"encoding/base64"
	"net/http"
)

// maxImagen es el tope de la imagen de un proyecto en el servidor.
const maxImagen = 4 << 20

const pideImagen = "Pide marcar «imagen» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien\nresponde por el agente) puedas hoy."

var (
	ordenProyectoImagen = orden{ruta: "proyecto imagen", args: "<org/proyecto> <archivo>", n: 2, hacer: (*peticion).proyectoImagen,
		ayuda: "Pone la imagen de un proyecto (JPG, PNG o WebP de hasta 4 MB). " + pideImagen}
	ordenProyectoImagenQuitar = orden{ruta: "proyecto imagen-quitar", args: "<org/proyecto>", n: 1, hacer: (*peticion).proyectoImagenQuitar,
		ayuda: "Quita la imagen subida de un proyecto. " + pideImagen}
)

func (p *peticion) proyectoImagen() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	datos, _, err := leerParaSubir(p.args[1], maxImagen)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta+"/image", nil, map[string]string{"content_base64": base64.StdEncoding.EncodeToString(datos)},
		func(struct{}) { p.di("Imagen guardada en %s.", linea(p.args[0])) })
}

func (p *peticion) proyectoImagenQuitar() error {
	ruta, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta+"/image", nil, nil, func(struct{}) { p.di("Imagen quitada de %s.", linea(p.args[0])) })
}
