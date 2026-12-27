package terminal

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---- llevarse los issues en un archivo ----

const pideExportarIssues = "Pide marcar «exportar issues» al aprobar la terminal (jh entrar) o al crear el token, y que tú (o quien responde\npor el agente) mantengas el proyecto."

var (
	ordenIssueExportar = orden{ruta: "issue exportar", args: "<org/proyecto>", opts: "[--sin-imagenes]", n: 1, marcas: []string{"sin-imagenes"}, hacer: (*peticion).issueExportar,
		ayuda: "Pide el archivo con los issues del proyecto. " + pideExportarIssues}
	ordenIssueExportacion = orden{ruta: "issue exportacion", args: "<org/proyecto> <id>", n: 2, hacer: (*peticion).issueExportacion,
		ayuda: "El estado de una exportación de issues tuya."}
	ordenIssueExportacionBajar = orden{ruta: "issue exportacion-bajar", args: "<org/proyecto> <id>", opts: "[--en CARPETA]", n: 2, valores: []string{"en"}, hacer: (*peticion).issueExportacionBajar,
		ayuda: "Baja el zip de una exportación de issues lista. No pisa un archivo que ya exista."}
)

type exportacionIssues struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Error     string    `json:"error"`
	Issues    int       `json:"issues"`
	Comments  int       `json:"comments"`
	Bytes     int64     `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *peticion) issueExportar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if p.marcas["sin-imagenes"] {
		q.Set("images", "false")
	}
	return hecho(p, http.MethodPost, base+"/issue-exports", q, nil, func(x exportacionIssues) {
		p.di("Exportación pedida: %s. Mira cómo va con «jh issue exportacion %s %s».", linea(x.ID), linea(p.args[0]), linea(x.ID))
	})
}

func (p *peticion) exportacionIssuesRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	id, err := p.idArg(1)
	if err != nil {
		return "", err
	}
	return base + "/issue-exports/" + id, nil
}

func (p *peticion) issueExportacion() error {
	ruta, err := p.exportacionIssuesRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x exportacionIssues) {
		p.di("%s  %s  %s  %d issues, %d comentarios, %d bytes %s", linea(x.ID), p.enClaraF(x.State), fecha(x.CreatedAt), x.Issues, x.Comments, x.Bytes, linea(x.Error))
	})
}

func (p *peticion) issueExportacionBajar() error {
	ruta, err := p.exportacionIssuesRuta()
	if err != nil {
		return err
	}
	dir := p.valores["en"]
	if dir == "" {
		dir = "."
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return uso("--en tiene que ser una carpeta que ya exista.")
	}
	var bajada error
	err = leer(p, ruta, nil, func(x exportacionIssues) {
		if x.State != "ready" {
			bajada = fallo(salidaNoExiste, "Esa exportación no está lista: "+p.enClaraF(x.State)+" "+linea(x.Error))
			return
		}
		// El nombre lo arma jh: el del servidor no decide dónde se escribe.
		nombre := "issues-" + strings.ReplaceAll(p.args[0], "/", "-") + "-" + x.CreatedAt.UTC().Format("20060102-1504") + ".zip"
		destino := filepath.Join(dir, nombre)
		if _, err := os.Lstat(destino); err == nil {
			bajada = uso("Ya existe " + linea(destino) + ": no se pisa.")
			return
		}
		if bajada = p.bajarUno(ruta+"/file", destino, archivoVersion{Name: nombre, Size: x.Bytes, sinHuella: true}); bajada == nil {
			p.di("%s", linea(destino))
		}
	})
	if err != nil {
		return err
	}
	return bajada
}
