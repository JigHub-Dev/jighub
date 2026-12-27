package terminal

// Las propuestas y los marcadores del zip de un proyecto, para `org importar`, y la lista de lo que el zip trae y no
// se monta. El zip es de fuera: las propuestas entran a nombre de «zip:…» (POST …/proposals/import), sus reseñas como
// comentarios, y ningún visto bueno viaja.

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	mudanzaPropuestasTope = 5000
	mudanzaParcheTope     = 12 << 20
	mudanzaLineasTope     = 16 << 20
	mudanzaComentarios    = 500 // los que admite el servidor por propuesta
)

type mudanzaPropuesta struct {
	Number    int                       `json:"numero"`
	Title     string                    `json:"titulo"`
	State     string                    `json:"estado"`
	Draft     bool                      `json:"borrador"`
	Trunk     string                    `json:"tronco"`
	Rev       int                       `json:"version"`
	Author    string                    `json:"autor"`
	CreatedAt time.Time                 `json:"creada"`
	BaseTx    uint64                    `json:"base"`
	Below     *int                      `json:"encima_de"`
	Labels    []string                  `json:"etiquetas"`
	Files     []mudanzaArchivoPropuesta `json:"archivos"`
	MergedTx  uint64                    `json:"unida_en"`
	MergedBy  string                    `json:"unida_por"`
	MergedAt  *time.Time                `json:"unida"`
	ClosedBy  string                    `json:"cerrada_por"`
	ClosedAt  *time.Time                `json:"cerrada"`
}

type mudanzaArchivoPropuesta struct {
	Path   string `json:"ruta"`
	Binary bool   `json:"binario"`
}

type mudanzaMarcador struct {
	Name   string `json:"nombre"`
	Kind   string `json:"tipo"`
	Tx     uint64 `json:"cambio"`
	Reason string `json:"motivo"`
}

type mudanzaComentario struct {
	Role      string    `json:"papel"`
	Author    string    `json:"autor"`
	Body      string    `json:"texto"`
	Path      string    `json:"archivo"`
	Line      int       `json:"linea"`
	CreatedAt time.Time `json:"creado"`
	Deleted   bool      `json:"borrado"`
	Hidden    bool      `json:"oculto"`
}

type mudanzaComentarioAPI struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// mudanzaLineas decodifica un archivo de líneas JSON del zip; nada si no está.
func mudanzaLineas[T any](z *zip.Reader, nombre string) ([]T, error) {
	datos, err := mudanzaLeer(z, nombre, mudanzaLineasTope)
	if err != nil || datos == nil {
		return nil, err
	}
	var out []T
	for d := json.NewDecoder(bytes.NewReader(datos)); ; {
		var x T
		if err := d.Decode(&x); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, errors.New("«" + nombre + "» no se entiende")
		}
		out = append(out, x)
	}
}

func mudanzaPropuestas(z *zip.Reader) ([]mudanzaPropuesta, error) {
	var out []mudanzaPropuesta
	for _, f := range z.File {
		resto, ok := strings.CutPrefix(f.Name, "propuestas/")
		n, esta := strings.CutSuffix(resto, "/propuesta.json")
		if !ok || !esta {
			continue
		}
		datos, err := mudanzaLeer(z, f.Name, 4<<20)
		if err != nil {
			return nil, err
		}
		var p mudanzaPropuesta
		if json.Unmarshal(datos, &p) != nil || p.Number < 1 || strconv.Itoa(p.Number) != n {
			return nil, errors.New("«" + f.Name + "» no se entiende")
		}
		if out = append(out, p); len(out) > mudanzaPropuestasTope {
			return nil, errors.New("demasiadas propuestas")
		}
	}
	slices.SortFunc(out, func(a, b mudanzaPropuesta) int { return a.Number - b.Number })
	return out, nil
}

// propuestas monta las abiertas, las unidas y las cerradas. Las que no se pueden traer enteras se dicen por su número.
func (m *mudanza) propuestas(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	todas, err := mudanzaPropuestas(z)
	if err != nil {
		m.fallo(m.p.tr("las propuestas de ")+ref, err)
		return
	}
	if len(todas) == 0 {
		return
	}
	sinMontar := func(err error) {
		var nombres []string
		for _, x := range todas {
			nombres = append(nombres, "#"+strconv.Itoa(x.Number))
		}
		m.aMano(m.p.tr("%s: propuestas sin montar (%s): %s."), ref, strings.Join(nombres, ", "), err.Error())
	}
	var indice struct {
		Proyecto string `json:"proyecto"`
	}
	datos, err := mudanzaLeer(z, "indice.json", 64<<20)
	if err != nil || json.Unmarshal(datos, &indice) != nil || indice.Proyecto == "" {
		sinMontar(errors.New("el zip no dice de qué proyecto es"))
		return
	}
	numeros, err := m.numerosDe(slug, ruta, z)
	if err != nil {
		sinMontar(err)
		return
	}
	for _, x := range todas {
		m.propuesta(ref, ruta, indice.Proyecto, x, numeros, z)
	}
}

func (m *mudanza) propuesta(ref, ruta, origen string, x mudanzaPropuesta, numeros map[uint64]uint64, z *zip.Reader) {
	que := m.p.tr("la propuesta ") + "#" + strconv.Itoa(x.Number) + " de " + ref
	aMano := func(porque string) { m.aMano(m.p.tr("%s: queda en el zip (%s)."), que, porque) }
	dir := "propuestas/" + strconv.Itoa(x.Number) + "/"
	parche, err := mudanzaLeer(z, dir+"cambios.diff", mudanzaParcheTope)
	if err != nil {
		aMano(err.Error())
		return
	}
	base, esta := numeros[x.BaseTx]
	unida, estaUnida := numeros[x.MergedTx]
	entero := 0
	for l := range strings.Lines(string(parche)) {
		if strings.HasPrefix(l, "diff --git ") {
			entero++
		}
	}
	switch {
	case x.Trunk != "" && x.Trunk != "principal":
		aMano(m.p.tr("va a otro tronco, que no viaja"))
		return
	case x.Below != nil:
		aMano(m.p.tr("va encima de otra propuesta"))
		return
	case slices.ContainsFunc(x.Files, func(f mudanzaArchivoPropuesta) bool { return f.Binary }) || entero != len(x.Files) || entero == 0:
		aMano(m.p.tr("tiene archivos que el zip no lleva enteros, como binarios o solo renombrados"))
		return
	case !esta || x.State == "merged" && !estaUnida:
		aMano(m.p.tr("el código del que parte no está igual en este proyecto"))
		return
	}
	cuerpo := map[string]any{"origin": origen, "number": x.Number, "title": x.Title, "author": x.Author, "base_tx": base,
		"patch": string(parche), "draft": x.Draft, "created_at": x.CreatedAt}
	comentarios, err := mudanzaLineas[mudanzaComentario](z, dir+"comentarios.jsonl")
	if err != nil {
		aMano(err.Error())
		return
	}
	lista := []mudanzaComentarioAPI{}
	for _, c := range comentarios {
		if c.Deleted || c.Hidden || strings.TrimSpace(c.Body) == "" {
			continue
		}
		if c.Role == "description" {
			cuerpo["body"] = c.Body
			continue
		}
		lista = append(lista, c.aviado())
	}
	// Cómo quedó allí, con su fecha: aquí se apunta con la de hoy.
	switch {
	case x.State == "merged":
		cuerpo["state"], cuerpo["merged_tx"], cuerpo["by"] = "merged", unida, x.MergedBy
		if x.MergedAt != nil {
			lista = append(lista, mudanzaComentarioAPI{x.MergedBy, strings.Replace(m.p.tr("En el origen se unió el %s."), "%s", x.MergedAt.Format("2006-01-02"), 1), *x.MergedAt})
		}
	case x.State != "open":
		cuerpo["state"], cuerpo["by"] = "closed", x.ClosedBy
		if x.ClosedAt != nil {
			lista = append(lista, mudanzaComentarioAPI{x.ClosedBy, strings.Replace(m.p.tr("En el origen se cerró sin unir el %s."), "%s", x.ClosedAt.Format("2006-01-02"), 1), *x.ClosedAt})
		}
	}
	// Los vistos buenos y los cambios pedidos del origen son historia: se cuentan como comentarios y no valen aquí.
	resenas, err := mudanzaLineas[struct {
		Kind   string    `json:"que"`
		Author string    `json:"autor"`
		At     time.Time `json:"fecha"`
		Data   struct {
			Verdict string `json:"verdict"`
			Version int    `json:"version"`
		} `json:"datos"`
	}](z, dir+"revisiones.jsonl")
	if err != nil {
		aMano(err.Error())
		return
	}
	for _, r := range resenas {
		texto := ""
		switch r.Data.Verdict {
		case "approve":
			texto = m.p.tr("En el origen le dio el visto bueno (versión %d). Aquí no cuenta.")
		case "request_changes":
			texto = m.p.tr("En el origen pidió cambios (versión %d).")
		}
		if r.Kind == "proposal_verdict" && texto != "" {
			lista = append(lista, mudanzaComentarioAPI{r.Author, strings.Replace(texto, "%d", strconv.Itoa(r.Data.Version), 1), r.At})
		}
	}
	slices.SortStableFunc(lista, func(a, b mudanzaComentarioAPI) int { return a.CreatedAt.Compare(b.CreatedAt) })
	if len(lista) > mudanzaComentarios {
		m.aMano(m.p.tr("%s: entran %d de sus %d comentarios; los demás quedan en el zip."), que, mudanzaComentarios, len(lista))
		lista = lista[:mudanzaComentarios]
	}
	cuerpo["comments"] = lista
	datos, err := m.pedir(http.MethodPost, ruta+"/proposals/import", cuerpo)
	var hecha struct {
		Number   int  `json:"number"`
		Existing bool `json:"existing"`
	}
	if err == nil && (json.Unmarshal(datos, &hecha) != nil || hecha.Number < 1) {
		err = noSeEntiende()
	}
	if err != nil {
		m.ajusteNo(que, err)
		return
	}
	if hecha.Existing {
		m.listo(m.p.tr("%s: ya estaba, no se toca"), que)
		return
	}
	m.listo(m.p.tr("%s: propuesta #%d, con el autor como texto y sin avisos"), que, hecha.Number)
	for _, e := range x.Labels {
		if !mudanzaTramo(e) {
			m.aMano(m.p.tr("%s: ponle tú la etiqueta «%s»."), que, e)
			continue
		}
		if _, err := m.pedir(http.MethodPut, ruta+"/proposals/"+strconv.Itoa(hecha.Number)+"/labels/"+url.PathEscape(e), nil); err != nil {
			m.aMano(m.p.tr("%s: ponle tú la etiqueta «%s»."), que, e)
		}
	}
}

// marcadores pone los que se crearon a mano; los de las versiones los pone publicar cada una.
func (m *mudanza) marcadores(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	que := m.p.tr("los marcadores de ") + ref
	todos, err := mudanzaLineas[mudanzaMarcador](z, "marcadores.jsonl")
	if err != nil {
		m.fallo(que, err)
		return
	}
	versiones, err := mudanzaVersiones(z)
	if err != nil {
		return // ya lo dijo «versiones»
	}
	deVersion := map[string]bool{}
	for _, v := range versiones {
		deVersion[v.Tag] = true
	}
	todos = slices.DeleteFunc(todos, func(x mudanzaMarcador) bool { return deVersion[x.Name] })
	if len(todos) == 0 {
		return
	}
	numeros, err := m.numerosDe(slug, ruta, z)
	for _, x := range todos {
		uno := m.p.tr("el marcador ") + x.Name + " de " + ref
		k, esta := numeros[x.Tx]
		switch {
		case err != nil:
			m.aMano(m.p.tr("%s: ponlo tú (%s)."), uno, err.Error())
		case !esta:
			m.aMano(m.p.tr("%s: ponlo tú (%s)."), uno, m.p.tr("su @N no está igual en este proyecto"))
		default:
			motivo := x.Reason
			if strings.TrimSpace(motivo) == "" {
				motivo = m.p.tr("Traído de otra instalación")
			}
			m.paso(uno, http.MethodPost, ruta+"/markers", map[string]any{"name": x.Name, "tx": k, "reason": motivo, "kind": x.Kind})
		}
	}
}

// numerosDe es numeros, hecho una sola vez por proyecto.
func (m *mudanza) numerosDe(slug, ruta string, z *zip.Reader) (map[uint64]uint64, error) {
	if m.numerosVistos == nil {
		m.numerosVistos = map[string]mudanzaNumeros{}
	}
	if n, ok := m.numerosVistos[slug]; ok {
		return n.de, n.err
	}
	tmp, err := os.MkdirTemp("", "jh-numeros-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	de, err := m.numeros(slug, ruta, z, tmp)
	m.numerosVistos[slug] = mudanzaNumeros{de, err}
	return de, err
}

type mudanzaNumeros struct {
	de  map[uint64]uint64
	err error
}

// noViaja dice con nombres lo que el zip trae y aquí no se rehace.
func (m *mudanza) noViaja(slug string, z *zip.Reader) {
	lineas := func(nombre string) int {
		datos, err := mudanzaLeer(z, nombre, mudanzaLineasTope)
		if err != nil {
			return 1 // hay algo, aunque no quepa contarlo
		}
		return bytes.Count(datos, []byte("\n"))
	}
	var dejados int
	portada := false
	for _, f := range z.File {
		switch {
		case strings.HasPrefix(f.Name, "dejado/") && !strings.HasSuffix(f.Name, ".json"):
			dejados++
		case strings.HasPrefix(f.Name, "portada."):
			portada = true
		}
	}
	var excluido struct {
		Total int `json:"total"`
	}
	if datos, err := mudanzaLeer(z, "codigo-excluido.json", 8<<20); err == nil && datos != nil {
		_ = json.Unmarshal(datos, &excluido)
	}
	var que []string
	suma := func(n int, frase string) {
		if n > 0 {
			que = append(que, strings.Replace(m.p.tr(frase), "%d", strconv.Itoa(n), 1))
		}
	}
	suma(excluido.Total, "archivos del código que nunca subieron (%d, en codigo-excluido.json)")
	suma(lineas("cambios/peticiones.jsonl"), "peticiones de revisión (%d)")
	suma(lineas("wiki/sugerencias.jsonl"), "sugerencias a la wiki (%d)")
	suma(dejados, "archivos dejados en pedidos (%d)")
	suma(lineas("incidentes/notas.jsonl"), "notas de incidentes (%d)")
	if datos, err := mudanzaLeer(z, "despliegues.json", 8<<20); err != nil || mudanzaHayAlgo(datos) {
		que = append(que, m.p.tr("los despliegues"))
	}
	if portada {
		que = append(que, m.p.tr("la imagen del proyecto"))
	}
	if len(que) > 0 {
		m.aMano(m.p.tr("%s: el zip trae y aquí no se monta: %s."), m.destino+"/"+slug, strings.Join(que, ", "))
	}
}

// mudanzaHayAlgo dice si ese JSON tiene algo más que vacíos.
func mudanzaHayAlgo(datos []byte) bool {
	var v any
	if json.Unmarshal(datos, &v) != nil {
		return len(bytes.TrimSpace(datos)) > 0
	}
	return mudanzaConAlgo(v)
}
