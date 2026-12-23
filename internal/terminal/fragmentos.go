package terminal

// Los fragmentos sueltos: archivos de texto sin proyecto que se comparten con un enlace. Borrar desde aquí manda a la papelera;
// eliminar de verdad, uno entero o un comentario, no tiene orden: es de una persona.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/terminalid"
)

const (
	rutaFragmentos = "/api/v1/fragments"
	maxFragmento   = 1 << 20 // cada archivo
	maxFragmentos  = 2 << 20 // todos los de un fragmento
)

var reFragmento = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

type archivoDeFragmento struct {
	Name    string `json:"name"`
	Content string `json:"content"`
	Size    int    `json:"size,omitempty"`
}

type fragmento struct {
	Key         string               `json:"key"`
	URL         string               `json:"url"`
	Description string               `json:"description"`
	Visibility  string               `json:"visibility"`
	Owner       string               `json:"owner"`
	CreatedBy   string               `json:"created_by"`
	Revision    int                  `json:"revision"`
	CopiedFrom  string               `json:"copied_from"`
	UpdatedAt   time.Time            `json:"updated_at"`
	Files       []archivoDeFragmento `json:"files"`
}

// fragmentoRuta es la del primer argumento: el enlace del fragmento o las 22 letras del final.
func (p *peticion) fragmentoRuta() (string, error) {
	ref := strings.TrimSpace(p.args[0])
	if _, resto, hay := strings.Cut(ref, "/fragmentos/"); hay {
		ref = resto
	}
	if i := strings.IndexAny(ref, "/?#"); i >= 0 {
		ref = ref[:i]
	}
	if !reFragmento.MatchString(ref) {
		return "", uso("El fragmento es su enlace (.../fragmentos/ seguido de 22 letras) o esas 22 letras.")
	}
	return rutaFragmentos + "/" + ref, nil
}

func nombres(files []archivoDeFragmento) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = linea(f.Name)
	}
	return strings.Join(out, ", ")
}

func (p *peticion) fragmentos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	ruta, vacio := rutaFragmentos, "No tienes fragmentos."
	de, ajeno := p.valores["de"]
	switch {
	case ajeno && p.marcas["papelera"]:
		return uso("La papelera es la tuya: usa --papelera o --de, no los dos.")
	case ajeno:
		de = strings.TrimPrefix(de, "@")
		if slices.Contains([]string{"", ".", ".."}, de) {
			return uso("Ese usuario no vale.")
		}
		ruta, vacio = "/api/v1/users/"+url.PathEscape(de)+"/fragments", "No tiene fragmentos públicos."
	case p.marcas["papelera"]:
		q.Set("trashed", "true")
		vacio = "La papelera está vacía."
	}
	if v := p.valores["buscar"]; v != "" {
		q.Set("q", v)
		vacio = "Ningún fragmento de esa lista lleva ese texto."
	}
	return lista(p, ruta, q, vacio, func(f fragmento) {
		p.di("%s", partes(linea(f.Key), enClaroVisibilidad(f.Visibility), nombres(f.Files), linea(f.Description), fecha(f.UpdatedAt)))
	})
}

// guardarEn escribe el texto tal cual en un archivo nuevo. No pisa nada.
func (p *peticion) guardarEn(destino, texto string) error {
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	}
	defer f.Close()
	if _, err := f.WriteString(texto); err != nil {
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	p.diSinJSON("Guardado en %s.", linea(destino))
	return p.soltarJSON(archivoGuardado{Path: destino})
}

func (p *peticion) fragmentoVer() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	if v, ok := p.valores["version"]; ok {
		n, err := numero(v, "--version")
		if err != nil {
			return err
		}
		ruta += "/versions/" + n10(n)
	}
	datos, err := p.api(http.MethodGet, ruta, nil, nil)
	if err != nil {
		return err
	}
	var f fragmento
	if json.Unmarshal(datos, &f) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	files := f.Files
	nombre, uno := p.valores["archivo"]
	if uno {
		i := slices.IndexFunc(files, func(x archivoDeFragmento) bool { return x.Name == nombre })
		if i < 0 {
			return fallo(salidaNoExiste, "No tiene un archivo con ese nombre. Los que tiene: "+nombres(files))
		}
		files = files[i : i+1]
	}
	if destino, ok := p.valores["a"]; ok {
		if len(files) != 1 {
			return uso("Tiene varios archivos: di cuál con --archivo. Los que tiene: " + nombres(files))
		}
		return p.guardarEn(destino, files[0].Content)
	}
	return pintarRespuesta(p, datos, func(f fragmento) {
		p.di("%s", partes(linea(f.URL), enClaroVisibilidad(f.Visibility), "versión "+strconv.Itoa(f.Revision), arroba(f.Owner)))
		if f.CopiedFrom != "" {
			p.di("Copia de uno de %s", arroba(f.CopiedFrom))
		}
		p.cuerpo(f.Description)
		for _, x := range files {
			p.di("--- %s ---", linea(x.Name))
			p.cuerpo(x.Content)
		}
	})
}

func (p *peticion) fragmentoHistoria() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type version struct {
		Revision    int       `json:"revision"`
		Description string    `json:"description"`
		By          string    `json:"by"`
		Bytes       int       `json:"bytes"`
		CreatedAt   time.Time `json:"created_at"`
	}
	return lista(p, ruta+"/versions", q, "No hay versiones.", func(v version) {
		p.di("%s", partes("versión "+strconv.Itoa(v.Revision), arroba(v.By), fecha(v.CreatedAt), strconv.Itoa(v.Bytes)+" bytes", linea(v.Description)))
	})
}

// archivosDeFragmento lee lo de --poner: «archivo» o «nombre=archivo», y «nombre=-» es la entrada estándar.
func (p *peticion) archivosDeFragmento() ([]archivoDeFragmento, error) {
	poner := comas(p.valores["poner"])
	if len(poner) == 0 {
		return nil, nil
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return nil, err
	}
	var out []archivoDeFragmento
	total, entrada := 0, false
	for _, x := range poner {
		nombre, local, con := strings.Cut(x, "=")
		if !con {
			nombre, local = filepath.Base(x), x
		}
		var datos []byte
		if local == "-" {
			if !con || entrada {
				return nil, uso("La entrada estándar se usa una sola vez y con nombre: --poner nombre=-.")
			}
			entrada = true
			texto, err := p.leerArchivo(local, maxFragmento)
			if err != nil {
				return nil, err
			}
			datos = []byte(texto)
		} else if datos, _, err = leerParaSubir(local, maxFragmento); err != nil {
			return nil, err
		}
		if !utf8.Valid(datos) || bytes.ContainsRune(datos, 0) {
			return nil, uso("«" + linea(local) + "» no es texto: los fragmentos solo guardan texto.")
		}
		for _, secreto := range []string{s.Token, s.Refresco} {
			if len(secreto) >= 8 && bytes.Contains(datos, []byte(secreto)) {
				return nil, uso("«" + linea(local) + "» lleva el token de tu sesión: no se envía.")
			}
		}
		if total += len(datos); total > maxFragmentos {
			return nil, uso("Entre todos los archivos pasan de 2 MiB.")
		}
		out = append(out, archivoDeFragmento{Name: nombre, Content: string(datos)})
	}
	return out, nil
}

type envioFragmento struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

func envio(files []archivoDeFragmento) []envioFragmento {
	out := make([]envioFragmento, len(files))
	for i, f := range files {
		out[i] = envioFragmento{f.Name, f.Content}
	}
	return out
}

// guardado enseña el fragmento que dejó una escritura.
func (p *peticion) guardado(que string) func(fragmento) {
	return func(f fragmento) {
		p.di("%s: %s", que, linea(f.URL))
		p.di("%s", partes(enClaroVisibilidad(f.Visibility), "versión "+strconv.Itoa(f.Revision), nombres(f.Files)))
	}
}

func (p *peticion) fragmentoCrear() error {
	files, err := p.archivosDeFragmento()
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return uso("Di qué guardar: --poner archivo, o --poner nombre=- para leerlo de la entrada.")
	}
	in := map[string]any{"files": envio(files)}
	if v := p.valores["descripcion"]; v != "" {
		in["description"] = v
	}
	if v := p.valores["visibilidad"]; v != "" {
		in["visibility"] = v
	}
	return hecho(p, http.MethodPost, rutaFragmentos, nil, in, func(f fragmento) {
		p.guardado("Guardado")(f)
		p.paraDeshacer("fragmento borrar", f.URL)
	})
}

func (p *peticion) fragmentoEditar() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	in := map[string]any{}
	if v, ok := p.valores["descripcion"]; ok {
		in["description"] = v
	}
	if v, ok := p.valores["visibilidad"]; ok {
		in["visibility"] = v
	}
	if v, ok := p.valores["version"]; ok {
		n, err := numero(v, "--version")
		if err != nil {
			return err
		}
		in["base_revision"] = n
	}
	poner, err := p.archivosDeFragmento()
	if err != nil {
		return err
	}
	quitar := comas(p.valores["quitar"])
	if len(poner) > 0 || len(quitar) > 0 {
		// El servidor cambia la lista entera: se parte de la de ahora y se dice de qué versión salió.
		datos, err := p.api(http.MethodGet, ruta, nil, nil)
		if err != nil {
			return err
		}
		var actual fragmento
		if json.Unmarshal(datos, &actual) != nil || actual.Revision == 0 {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		files := actual.Files
		for _, nombre := range quitar {
			i := slices.IndexFunc(files, func(x archivoDeFragmento) bool { return x.Name == nombre })
			if i < 0 {
				return fallo(salidaNoExiste, "No tiene un archivo llamado «"+linea(nombre)+"». Los que tiene: "+nombres(files))
			}
			files = slices.Delete(files, i, i+1)
		}
		for _, nuevo := range poner {
			if i := slices.IndexFunc(files, func(x archivoDeFragmento) bool { return x.Name == nuevo.Name }); i >= 0 {
				files[i] = nuevo
			} else {
				files = append(files, nuevo)
			}
		}
		if len(files) == 0 {
			return uso("Un fragmento no se queda sin archivos: bórralo con «fragmento borrar».")
		}
		in["files"] = envio(files)
		if _, ok := in["base_revision"]; !ok {
			in["base_revision"] = actual.Revision
		}
	}
	if _, soloVersion := in["base_revision"]; len(in) == 0 || len(in) == 1 && soloVersion {
		return uso("Di qué cambiar: --poner, --quitar, --descripcion o --visibilidad.")
	}
	return hecho(p, http.MethodPatch, ruta, nil, in, p.guardado("Guardado"))
}

func (p *peticion) fragmentoBorrar() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	// Siempre a la papelera, también con la sesión de una persona: desde la terminal no se elimina para siempre.
	return hecho(p, http.MethodDelete, ruta, url.Values{"trash": {"true"}}, nil, func(struct{}) {
		p.di("En la papelera. Se recupera con «fragmento restaurar».")
	})
}

func (p *peticion) fragmentoRestaurar() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/restore", nil, nil, p.guardado("Recuperado"))
}

func (p *peticion) fragmentoCopiar() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/copy", nil, nil, p.guardado("Copia guardada"))
}

type comentarioDeFragmento struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	Hidden    bool      `json:"hidden"`
	CreatedAt time.Time `json:"created_at"`
}

func (p *peticion) fragmentoComentarios() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, ruta+"/comments", q, "No hay comentarios.", func(c comentarioDeFragmento) {
		oculto := ""
		if c.Hidden {
			oculto = "oculto"
		}
		p.di("%s", partes(linea(c.ID), arroba(c.Author), fecha(c.CreatedAt), oculto))
		p.cuerpo(c.Body)
	})
}

func (p *peticion) fragmentoComentar() error {
	ruta, err := p.fragmentoRuta()
	if err != nil {
		return err
	}
	texto, err := p.texto("texto", true)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/comments", nil, map[string]any{"body": texto}, func(c comentarioDeFragmento) {
		p.di("Comentado (%s).", linea(c.ID))
		if c.URL != "" {
			p.di("%s", linea(c.URL))
			p.di("La conversación: %s fragmento comentarios %s", terminalid.Nombre, linea(p.args[0]))
		}
	})
}
