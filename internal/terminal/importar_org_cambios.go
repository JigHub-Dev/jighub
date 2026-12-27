package terminal

// Lo que se habló de cada cambio, para `org importar`: cambios/N/comentarios.jsonl y cambios/revisiones.jsonl entran como
// comentarios en el @N que le toca aquí, con el autor como texto (POST …/changes/{tx}/import-comments). Una revisión del
// origen es un comentario: aquí no da el cambio por revisado.

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type mudanzaRevision struct {
	Tx        uint64     `json:"cambio"`
	State     string     `json:"veredicto"`
	Body      string     `json:"texto"`
	Author    string     `json:"autor"`
	CreatedAt time.Time  `json:"creada"`
	Withdrawn *time.Time `json:"retirada"`
	ResolvedB string     `json:"resuelta_por"`
	Answer    string     `json:"resolucion"`
}

// aviado es el comentario del origen como se manda: el de una línea lleva delante dónde estaba.
func (c mudanzaComentario) aviado() mudanzaComentarioAPI {
	if c.Path != "" {
		c.Body = "`" + strings.ReplaceAll(c.Path, "`", "'") + ":" + strconv.Itoa(c.Line) + "`\n\n" + c.Body
	}
	return mudanzaComentarioAPI{c.Author, c.Body, c.CreatedAt}
}

// mudanzaHabladoDeCambios junta, por cada @N del origen, sus comentarios y revisiones en orden.
func (m *mudanza) mudanzaHabladoDeCambios(z *zip.Reader) (map[uint64][]mudanzaComentarioAPI, error) {
	out := map[uint64][]mudanzaComentarioAPI{}
	for _, f := range z.File {
		resto, ok := strings.CutPrefix(f.Name, "cambios/")
		n, esta := strings.CutSuffix(resto, "/comentarios.jsonl")
		tx, err := strconv.ParseUint(n, 10, 62)
		if !ok || !esta || err != nil {
			continue
		}
		lineas, err := mudanzaLineas[mudanzaComentario](z, f.Name)
		if err != nil {
			return nil, err
		}
		for _, c := range lineas {
			if !c.Deleted && !c.Hidden && strings.TrimSpace(c.Body) != "" {
				out[tx] = append(out[tx], c.aviado())
			}
		}
	}
	revisiones, err := mudanzaLineas[mudanzaRevision](z, "cambios/revisiones.jsonl")
	if err != nil {
		return nil, err
	}
	for _, r := range revisiones {
		texto := m.p.tr("En el origen revisó este cambio: bien.")
		if r.State == "concern" {
			texto = m.p.tr("En el origen revisó este cambio: con reparos.")
		}
		if r.Withdrawn != nil {
			texto += " " + m.p.tr("Luego retiró la revisión.")
		}
		if strings.TrimSpace(r.Body) != "" {
			texto += "\n\n" + r.Body
		}
		if r.ResolvedB != "" {
			texto += "\n\n" + strings.Replace(m.p.tr("Resuelto allí por %s."), "%s", r.ResolvedB, 1) + " " + r.Answer
		}
		out[r.Tx] = append(out[r.Tx], mudanzaComentarioAPI{r.Author, strings.TrimSpace(texto), r.CreatedAt})
	}
	for _, l := range out {
		slices.SortStableFunc(l, func(a, b mudanzaComentarioAPI) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	return out, nil
}

// cambios monta lo que se habló de cada cambio.
func (m *mudanza) cambios(slug, ruta string, z *zip.Reader) {
	ref := m.destino + "/" + slug
	que := m.p.tr("los comentarios de cambios de ") + ref
	hablado, err := m.mudanzaHabladoDeCambios(z)
	if err != nil {
		m.fallo(que, err)
		return
	}
	if len(hablado) == 0 {
		return
	}
	var indice struct {
		Proyecto string `json:"proyecto"`
	}
	datos, err := mudanzaLeer(z, "indice.json", 64<<20)
	if err != nil || json.Unmarshal(datos, &indice) != nil || indice.Proyecto == "" {
		m.fallo(que, errors.New("el zip no dice de qué proyecto es"))
		return
	}
	numeros, err := m.numerosDe(slug, ruta, z)
	if err != nil {
		m.aMano(m.p.tr("%s: quedan en el zip (%s)."), que, err.Error())
		return
	}
	var sinSitio []string
	entran, estaban := 0, 0
	for _, tx := range slices.Sorted(maps.Keys(hablado)) {
		aqui, esta := numeros[tx]
		if !esta {
			sinSitio = append(sinSitio, "@"+strconv.FormatUint(tx, 10))
			continue
		}
		for tanda := range slices.Chunk(hablado[tx], mudanzaComentarios) {
			datos, err := m.pedir(http.MethodPost, ruta+"/changes/"+strconv.FormatUint(aqui, 10)+"/import-comments",
				map[string]any{"origin": indice.Proyecto, "comments": tanda})
			var r struct {
				Added    int `json:"added"`
				Existing int `json:"existing"`
			}
			if err == nil && json.Unmarshal(datos, &r) != nil {
				err = noSeEntiende()
			}
			if err != nil {
				m.ajusteNo(que+" (@"+strconv.FormatUint(tx, 10)+")", err)
				continue
			}
			entran, estaban = entran+r.Added, estaban+r.Existing
		}
	}
	if len(sinSitio) > 0 {
		m.aMano(m.p.tr("%s: los de %s quedan en el zip (ese @N no está igual en este proyecto)."), que, strings.Join(sinSitio, ", "))
	}
	if entran+estaban > 0 {
		m.listo(m.p.tr("%s: %d nuevos y %d que ya estaban, con el autor como texto y sin avisos"), que, entran, estaban)
	}
}
