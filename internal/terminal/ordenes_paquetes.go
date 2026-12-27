package terminal

// Los paquetes publicados. Retirar una versión (o poner un tope de versiones) no tiene órdenes aquí: lo que quite un agente por
// la API sale y vuelve con «quitado».

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const argsPaquete = "<org/proyecto> <formato> <nombre>"

func ordenesPaquetes() []orden {
	return []orden{
		{ruta: "paquetes", args: argsProyecto, opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).paquetes,
			ayuda: "Los paquetes publicados de un proyecto."},
		{ruta: "organizacion paquetes", args: "<organización>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).organizacionPaquetes,
			ayuda: "Los paquetes de los proyectos de la organización que puedes leer."},
		{ruta: "paquete como", args: argsProyecto, n: 1, hacer: (*peticion).paqueteComo,
			ayuda: "Cómo publicar e instalar paquetes de un proyecto: permiso, .npmrc, órdenes de npm y curl y el canje desde CI,\ncon la dirección de esta instalación."},
		{ruta: "paquete bajar", args: argsProyecto, opts: "[--en CARPETA] [--paquete NOMBRE] [--version V]", n: 1, valores: []string{"en", "paquete", "version"}, hacer: (*peticion).paqueteBajar,
			ayuda: "Baja los archivos de las versiones vigentes de los paquetes del proyecto (con --version, solo esa versión o etiqueta),\ncomprobando su SHA-256. Repetirla sigue donde quedó."},
		{ruta: "paquete ver", args: argsPaquete, n: 3, hacer: (*peticion).paqueteVer,
			ayuda: "Un paquete con sus versiones, etiquetas y de qué @N salió cada una."},
		{ruta: "paquete etiquetar", args: argsPaquete + " <etiqueta> <versión>", n: 5, hacer: (*peticion).paqueteEtiquetar,
			ayuda: "Pone o mueve una etiqueta (latest, beta) a una versión. Pide package.publish, que una sesión de «entrar» no lleva:\nse entra con un token que lo tenga (jh entrar <dirección> --con-token)."},
		{ruta: "paquete desetiquetar", args: argsPaquete + " <etiqueta>", n: 4, hacer: (*peticion).paqueteDesetiquetar,
			ayuda: "Quita una etiqueta de un paquete; las versiones se quedan. Pide package.publish, como «paquete etiquetar»."},
	}
}

type paqueteJSON struct {
	Format    string    `json:"format"`
	Name      string    `json:"name"`
	Project   string    `json:"project"`
	Latest    string    `json:"latest_version"`
	Downloads int64     `json:"downloads"`
	Keep      int       `json:"keep_versions"`
	Updated   time.Time `json:"updated_at"`
}

func (p *peticion) listaPaquetes(ruta string) error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta, q, "No hay paquetes.", func(x paqueteJSON) {
		p.di("%s", partes(linea(x.Format), linea(x.Name), linea(x.Latest), linea(x.Project), strconv.FormatInt(x.Downloads, 10)+" descargas", fecha(x.Updated)))
	})
}

func (p *peticion) paquetes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.listaPaquetes(base + "/packages")
}

func (p *peticion) paqueteComo() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/packages/setup", nil, func(x struct {
		Permission      string `json:"publish_permission"`
		CanPublish      bool   `json:"can_publish"`
		Blocked         string `json:"publish_blocked"`
		NPMRC           string `json:"npmrc"`
		PackageJSON     string `json:"package_json"`
		NPMPublish      string `json:"npm_publish"`
		NPMInstall      string `json:"npm_install"`
		GenericPublish  string `json:"generic_publish"`
		GenericDownload string `json:"generic_download"`
		CICommand       string `json:"ci_command"`
		CINote          string `json:"ci_note"`
		Limits          string `json:"limits"`
		Formats         []struct {
			Format     string `json:"format"`
			ConfigName string `json:"config_name"`
			Config     string `json:"config"`
			Publish    string `json:"publish"`
			Install    string `json:"install"`
		} `json:"formats"`
	}) {
		if x.CanPublish {
			p.di("Publicar pide el permiso %s: este token lo tiene. Va en la variable JIGHUB_TOKEN.", linea(x.Permission))
		} else {
			p.di("Publicar pide el permiso %s: con este token no se puede. %s", linea(x.Permission), linea(x.Blocked))
		}
		trozo := func(titulo, texto string) {
			p.di("%s:", titulo)
			p.di("%s", strings.TrimSuffix(bloque(texto), "\n"))
		}
		trozo(p.tr("npm, en .npmrc"), x.NPMRC)
		trozo(p.tr("npm, en package.json"), x.PackageJSON)
		trozo("npm, publicar e instalar", x.NPMPublish+"\n"+x.NPMInstall)
		trozo(p.tr("Archivo suelto, publicar (NOMBRE, VERSION y ARCHIVO son los tuyos)"), x.GenericPublish)
		trozo("Archivo suelto, bajar", x.GenericDownload)
		for _, f := range x.Formats {
			if f.Config != "" {
				trozo(linea(f.Format)+p.tr(", en ")+linea(f.ConfigName), f.Config)
			}
			trozo(linea(f.Format)+", publicar e instalar", f.Publish+"\n"+f.Install)
		}
		trozo(p.tr("Desde CI, sin guardar ningún token"), x.CICommand)
		p.di("%s", linea(x.CINote))
		p.di("Topes: %s", linea(x.Limits))
	})
}

func (p *peticion) organizacionPaquetes() error {
	ruta, err := p.rutaOrg("/packages")
	if err != nil {
		return err
	}
	return p.listaPaquetes(ruta)
}

// sinAmbito quita el «@org/» con el que las listas nombran un paquete: las rutas llevan solo el nombre.
func sinAmbito(proyecto, nombre string) string {
	org, _, _ := strings.Cut(proyecto, "/")
	return strings.TrimPrefix(nombre, "@"+org+"/")
}

// rutaPaquete es la del paquete nombrado. El nombre puede llevar barras (npm, contenedores): viaja escapado.
func (p *peticion) rutaPaquete(resto ...string) (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	ruta := base + "/packages"
	for _, s := range append([]string{p.args[1], sinAmbito(p.args[0], p.args[2])}, resto...) {
		if s == "" || s == "." || s == ".." {
			return "", uso("Di el formato, el nombre y lo demás tal como los enseña «paquetes».")
		}
		ruta += "/" + url.PathEscape(s)
	}
	return ruta, nil
}

func (p *peticion) paqueteVer() error {
	ruta, err := p.rutaPaquete()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		paqueteJSON
		Versions []struct {
			Version   string     `json:"version"`
			File      string     `json:"file"`
			SHA256    string     `json:"sha256"`
			Tx        uint64     `json:"tx"`
			Declared  bool       `json:"tx_declared"`
			Tags      []string   `json:"tags"`
			By        string     `json:"published_by"`
			At        time.Time  `json:"published_at"`
			Retracted *time.Time `json:"retracted_at"`
			Trashed   *time.Time `json:"trashed_at"`
		} `json:"versions"`
		Install *struct {
			NPMRC      string `json:"npmrc"`
			ConfigName string `json:"config_name"`
			Config     string `json:"config"`
			Command    string `json:"command"`
		} `json:"install"`
	}) {
		conservar := p.tr("conserva todas las versiones")
		if x.Keep > 0 {
			conservar = "conserva " + strconv.Itoa(x.Keep) + p.tr(" versiones (las que sobren al publicar van a «quitado»)")
		}
		p.di("%s", partes(linea(x.Format), linea(x.Name), conservar))
		for _, v := range x.Versions {
			origen, retirada := "", ""
			if v.Tx > 0 {
				origen = p.tr("de @") + n10(v.Tx)
				if v.Declared {
					origen += " (declarado)"
				}
			}
			if v.Retracted != nil {
				retirada = "retirada"
			} else if v.Trashed != nil {
				retirada = p.tr("en la papelera")
			}
			p.di("  %s", partes(linea(v.Version), linea(strings.Join(v.Tags, ",")), origen, linea(v.By), fecha(v.At), retirada))
			if v.File != "" {
				p.di("    %s", partes(linea(v.File), "sha256:"+linea(v.SHA256)))
			}
		}
		if i := x.Install; i != nil {
			if i.NPMRC != "" {
				p.di("En .npmrc:")
				p.di("%s", strings.TrimSuffix(bloque(i.NPMRC), "\n"))
			}
			if i.Config != "" {
				p.di("En %s:", linea(i.ConfigName))
				p.di("%s", strings.TrimSuffix(bloque(i.Config), "\n"))
			}
			p.di("Para instalar:")
			p.di("%s", strings.TrimSuffix(bloque(i.Command), "\n"))
		}
	})
}

func (p *peticion) paqueteEtiquetar() error {
	ruta, err := p.rutaPaquete("tags", p.args[3])
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"version": p.args[4]}, func(struct{}) {
		p.di("La etiqueta %s está en %s.", linea(p.args[3]), linea(p.args[4]))
	})
}

func (p *peticion) paqueteDesetiquetar() error {
	ruta, err := p.rutaPaquete("tags", p.args[3])
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Quitada la etiqueta %s.", linea(p.args[3])) })
}
