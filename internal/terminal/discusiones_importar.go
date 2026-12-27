package terminal

// «discusion importar»: traer las discusiones de la exportación de un proyecto, desde su zip, su carpeta descomprimida o la
// carpeta «discusiones». Solo se sube esa carpeta: la exportación entera puede pesar mucho más.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
)

const (
	discusionesZipSube  = 16 << 20 // lo que admite el servidor
	discusionesEntrada  = 4 << 20  // el archivo más grande que admite
	discusionesEnTotal  = 96 << 20 // lo que suman descomprimidos
	discusionesPrefijo  = "discusiones/"
	discusionesSinNada  = "Ahí no hay discusiones: hace falta la carpeta «discusiones» de la exportación de un proyecto."
	discusionesPesaPico = "Las discusiones pesan más de 16 MiB. Súbelas en varias partes: lo que ya esté no se duplica."
)

var ordenDiscusionImportar = orden{ruta: "discusion importar", args: "<org/proyecto> <zip|carpeta>", n: 2, hacer: (*peticion).discusionImportar,
	ayuda: "Trae las discusiones de la exportación de un proyecto («proyecto exportar»): vale su zip, la carpeta descomprimida o la carpeta\n" +
		"«discusiones». El autor queda como texto, sin cuenta, y nadie recibe avisos. Lo que ya está no se toca. Hay que mantener el proyecto."}

// discusionesArchivo dice si la ruta, dentro de «discusiones/», es de las que se suben.
var discusionesArchivo = regexp.MustCompile(`^(categorias\.json|[0-9]{1,10}/(discusion\.json|comentarios\.jsonl))$`)

// empaquetarDiscusiones hace el zip que se sube con los archivos de fsys cuyo nombre empieza por prefijo. Devuelve también
// cuántas discusiones lleva.
func empaquetarDiscusiones(fsys fs.FS, prefijo string) ([]byte, int, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	n, total := 0, 0
	raiz := strings.TrimSuffix(prefijo, "/")
	if raiz == "" {
		raiz = "."
	}
	err := fs.WalkDir(fsys, raiz, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return uso("No se pudo leer «" + linea(name) + "».")
		}
		resto := strings.TrimPrefix(name, prefijo)
		if d.IsDir() || !d.Type().IsRegular() || !discusionesArchivo.MatchString(resto) {
			return nil
		}
		f, err := fsys.Open(name)
		if err != nil {
			return uso("No se pudo leer «" + linea(name) + "».")
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, discusionesEntrada+1))
		if err != nil || len(data) > discusionesEntrada {
			return uso("«" + linea(name) + "» no se puede leer o pasa de 4 MiB.")
		}
		if total += len(data); total > discusionesEnTotal || buf.Len() > discusionesZipSube {
			return uso(discusionesPesaPico)
		}
		w, err := zw.Create(discusionesPrefijo + resto)
		if err != nil {
			return err
		}
		if strings.HasSuffix(resto, "/discusion.json") {
			n++
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	if buf.Len() > discusionesZipSube {
		return nil, 0, uso(discusionesPesaPico)
	}
	return buf.Bytes(), n, nil
}

// discusionesDe busca las discusiones en origen: un zip o una carpeta.
func discusionesDe(origen string) ([]byte, int, error) {
	info, err := os.Stat(origen)
	if err != nil {
		return nil, 0, uso("No se pudo abrir «" + linea(origen) + "».")
	}
	var fsys fs.FS
	if info.IsDir() {
		root, err := os.OpenRoot(origen) // no sigue enlaces que se salgan
		if err != nil {
			return nil, 0, uso("No se pudo abrir esa carpeta.")
		}
		defer root.Close()
		fsys = root.FS()
	} else {
		z, err := zip.OpenReader(origen)
		if err != nil {
			return nil, 0, uso("«" + linea(origen) + "» no es un zip, o está dañado.")
		}
		defer z.Close()
		fsys = z
	}
	prefijo := ""
	if st, err := fs.Stat(fsys, "discusiones"); err == nil && st.IsDir() {
		prefijo = discusionesPrefijo
	}
	data, n, err := empaquetarDiscusiones(fsys, prefijo)
	if err == nil && n == 0 {
		err = uso(discusionesSinNada)
	}
	return data, n, err
}

type discusionesTraidas struct {
	Created  int `json:"created"`
	Existing int `json:"existing"`
	Comments int `json:"comments"`
	Hidden   int `json:"hidden"`
	Skipped  []struct {
		Title string `json:"title"`
		Why   string `json:"why"`
	} `json:"skipped"`
	More int `json:"more"`
}

func (p *peticion) discusionImportar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	data, _, err := discusionesDe(p.args[1])
	if err != nil {
		return err
	}
	datos, err := p.enviar(http.MethodPost, base+"/discussions/import", nil, data, map[string]string{"Content-Type": "application/zip"})
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(r discusionesTraidas) {
		p.di("Discusiones nuevas: %d. Ya estaban (no se tocaron): %d. Comentarios nuevos: %d.", r.Created, r.Existing, r.Comments)
		if r.Hidden > 0 {
			p.di("Comentarios ocultos o borrados en el origen, que no vienen: %d.", r.Hidden)
		}
		for _, s := range r.Skipped {
			p.di("No entró: %s", partes(linea(s.Title), linea(s.Why)))
		}
		if r.More > 0 {
			p.di("Y %d más.", r.More)
		}
	})
}

// discusiones monta las de un proyecto desde su zip de exportación («org importar»).
func (m *mudanza) discusiones(slug, ruta string, z *zip.Reader) {
	que := m.p.tr("las discusiones de ") + m.destino + "/" + slug
	if _, err := fs.Stat(z, "discusiones"); err != nil {
		return // el proyecto no tenía
	}
	data, n, err := empaquetarDiscusiones(z, discusionesPrefijo)
	if err != nil {
		m.fallo(que, err)
		return
	}
	if n == 0 {
		return
	}
	datos, err := m.p.enviar(http.MethodPost, ruta+"/discussions/import", nil, data, map[string]string{"Content-Type": "application/zip"})
	var r discusionesTraidas
	if err == nil {
		err = json.Unmarshal(datos, &r)
	}
	if err != nil {
		m.fallo(que, err)
		return
	}
	m.listo(m.p.tr("%s: %d nuevas, %d ya estaban, %d comentarios"), que, r.Created, r.Existing, r.Comments)
	if len(r.Skipped) > 0 {
		m.aMano(m.p.tr("%s: %d no entraron."), que, len(r.Skipped)+r.More)
	}
}
