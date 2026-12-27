package terminal

// Leer el código sin carpeta de jig: lo mismo que la pestaña Código de la web.

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

// troncoLeido pone --tronco en la consulta; sin él, principal.
func (p *peticion) troncoLeido(q url.Values) {
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
}

// paraEscribir acompaña al @N leído: «escribir» lo pide en --base, y solo escribe en principal.
func (p *peticion) paraEscribir() string {
	if v := p.valores["tronco"]; v != "" && v != "principal" {
		return ""
	}
	return p.tr(" (es el --base de «escribir»)")
}

// refCambio pone --cambio en la consulta; sin él, la punta.
func (p *peticion) refCambio(q url.Values) error {
	v, ok := p.valores["cambio"]
	if !ok {
		return nil
	}
	ref, _, err := cambioOMarcador(strings.TrimPrefix(v, "@"), "--cambio")
	if err != nil {
		return err
	}
	q.Set("ref", ref)
	return nil
}

// cambioOMarcador lee un número de cambio o el nombre de un marcador («produccion»), que resuelve el servidor. n es 0 si es un
// marcador.
func cambioOMarcador(s, que string) (ref string, n uint64, err error) {
	if s != "" && s[0] >= 'a' && s[0] <= 'z' {
		return s, 0, nil
	}
	if n, err = numero(s, que); err != nil {
		return "", 0, err
	}
	return n10(n), n, nil
}

func (p *peticion) archivos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	if p.marcas["motivos"] {
		q.Set("changes", "true")
	}
	if v := p.valores["limite"]; v != "" {
		q.Set("limit", v)
	}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	err = leer(p, base+"/tree", q, func(t struct {
		Tx      uint64  `json:"tx"`
		Total   *int    `json:"total"`
		Next    *string `json:"next"`
		Entries []struct {
			Name  string `json:"name"`
			Kind  string `json:"kind"`
			Size  int64  `json:"size"`
			Files int    `json:"files"`
			Last  uint64 `json:"last_tx"`
			Why   *struct {
				Agent  string `json:"agent"`
				Motive string `json:"motive"`
				firmado.Otros
			} `json:"last_change"`
		} `json:"entries"`
	}) {
		p.di("En @%s:", n10(t.Tx))
		if len(t.Entries) == 0 {
			p.di("No hay archivos.")
		}
		for _, e := range t.Entries {
			nombre, tamano := linea(e.Name), strconv.FormatInt(e.Size, 10)+" B"
			if nombre != e.Name { // espacios de más, saltos o caracteres ocultos: tal cual es, para poder copiarlo
				nombre = citarExacto(e.Name)
			}
			switch e.Kind {
			case "dir":
				nombre, tamano = nombre+"/", strconv.Itoa(e.Files)+" archivos"
				if e.Files == 1 {
					tamano = "1 archivo"
				}
			case "symlink":
				nombre += " (enlace)"
			}
			who, why := "", ""
			if e.Why != nil {
				who, why = linea(e.Why.Junto(e.Why.Agent)), p.motivoCorto(e.Why.Motive)
			}
			p.di("%s", partes(nombre, tamano, "@"+n10(e.Last), who, why))
		}
		if t.Next != nil && t.Total != nil {
			p.di("Son %d en total. Sigue con --despues %q --cambio @%s.", *t.Total, linea(*t.Next), n10(t.Tx))
		}
	})
	if ruta := strings.Trim(p.valores["ruta"], "/"); ruta != "" {
		return conPista(err, p.pistaRuta(p.args[0], ruta))
	}
	return err
}

func (p *peticion) borrados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	if v := p.valores["nombre"]; v != "" {
		q.Set("q", v)
	}
	return lista(p, base+"/deleted-files", q, "No hay archivos borrados ahí.", func(f struct {
		Path    string `json:"path"`
		Tx      uint64 `json:"tx"`
		LastRef uint64 `json:"last_ref"`
		Agent   string `json:"agent"`
		Motive  string `json:"motive"`
		MovedTo string `json:"moved_to"`
		firmado.Otros
	}) {
		moved := ""
		if f.MovedTo != "" {
			moved = "movido a " + linea(f.MovedTo)
		}
		p.di("%s", partes(linea(f.Path), p.tr("borrado en @")+n10(f.Tx), moved, p.tr("estaba en @")+n10(f.LastRef), linea(f.Junto(f.Agent)), p.motivoCorto(f.Motive)))
	})
}

func (p *peticion) peso() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return err
		}
		q.Set("limit", n10(n))
	}
	return leer(p, base+"/size", q, func(t struct {
		Tx      uint64 `json:"tx"`
		Files   int64  `json:"files"`
		Bytes   int64  `json:"bytes"`
		Total   int64  `json:"entries_total"`
		Entries []struct {
			Path  string `json:"path"`
			Kind  string `json:"kind"`
			Files int64  `json:"files"`
			Bytes int64  `json:"bytes"`
		} `json:"entries"`
		Largest []struct {
			Path  string `json:"path"`
			Bytes int64  `json:"bytes"`
		} `json:"largest"`
	}) {
		p.di("En @%s: %d archivos, %d B.", n10(t.Tx), t.Files, t.Bytes)
		for _, e := range t.Entries {
			nombre, cuantos := linea(e.Path), ""
			if e.Kind == "dir" {
				nombre, cuantos = nombre+"/", strconv.FormatInt(e.Files, 10)+" archivos"
			}
			p.di("%s", partes(nombre, strconv.FormatInt(e.Bytes, 10)+" B", cuantos))
		}
		if mas := t.Total - int64(len(t.Entries)); mas > 0 {
			p.di("Hay más: %d que pesan menos. Entra en una carpeta con --ruta CARPETA para verlos.", mas)
		}
		if len(t.Largest) > 0 {
			p.di("Archivos más grandes:")
		}
		for _, f := range t.Largest {
			p.di("%s", partes(linea(f.Path), strconv.FormatInt(f.Bytes, 10)+" B"))
		}
	})
}

func (p *peticion) masCambiados() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	for marca, param := range map[string]string{"dias": "days", "limite": "limit"} {
		if v := p.valores[marca]; v != "" {
			n, err := numero(v, "--"+marca)
			if err != nil {
				return err
			}
			q.Set(param, n10(n))
		}
	}
	return leer(p, base+"/most-changed", q, func(t struct {
		Days  int `json:"days"`
		Files []struct {
			Path    string `json:"path"`
			Changes int    `json:"changes"`
			Agents  int    `json:"agents"`
			Reverts int    `json:"reverts"`
		} `json:"files"`
		Truncated bool `json:"truncated"`
	}) {
		if len(t.Files) == 0 {
			p.di("Nada cambió ahí en %d días.", t.Days)
		}
		for _, f := range t.Files {
			revertidos := ""
			if f.Reverts > 0 {
				revertidos = strconv.Itoa(f.Reverts) + " reversiones"
			}
			p.di("%s", partes(linea(f.Path), strconv.Itoa(f.Changes)+" cambios", strconv.Itoa(f.Agents)+" agentes", revertidos))
		}
		if t.Truncated {
			como := p.tr("Con --limite N ves hasta 100")
			if len(t.Files) >= 100 {
				como = p.tr("Acota con --ruta CARPETA")
			}
			p.di("Hay más: salen los %d que más cambian. %s.", len(t.Files), como)
		}
	})
}

func (p *peticion) buscarArchivos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"q": {p.args[1]}}
	if err := p.refCambio(q); err != nil {
		return err
	}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return err
		}
		q.Set("limit", n10(n))
	}
	return leer(p, base+"/files", q, func(x struct {
		Tx    uint64 `json:"tx"`
		Trunk string `json:"trunk"`
		Total int    `json:"total"`
		Next  string `json:"next"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}) {
		if x.Total == 0 {
			p.di("En %s@%s ningún archivo cumple esa búsqueda.", linea(x.Trunk), n10(x.Tx))
			return
		}
		p.di("En %s@%s:", linea(x.Trunk), n10(x.Tx))
		for _, f := range x.Files {
			p.di("%s", linea(f.Path))
		}
		switch {
		case x.Next != "":
			p.di("Cumplen %d; para seguir: --despues %s", x.Total, linea(x.Next))
		case x.Total > len(x.Files) && q.Get("after") == "":
			p.di("Cumplen %d: acota con más palabras o con ruta:.", x.Total)
		}
	})
}

func (p *peticion) lenguajes() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if err := p.refCambio(q); err != nil {
		return err
	}
	return leer(p, base+"/languages", q, func(x struct {
		Tx        uint64 `json:"tx"`
		Languages []struct {
			Name    string  `json:"name"`
			Files   int     `json:"files"`
			Percent float64 `json:"percent"`
		} `json:"languages"`
	}) {
		if len(x.Languages) == 0 {
			p.di("En @%s no hay código que repartir por lenguajes ahí.", n10(x.Tx))
			return
		}
		for _, l := range x.Languages {
			p.di("%5.1f %%  %s (%d archivos)", l.Percent, linea(l.Name), l.Files)
		}
	})
}

type archivoLeido struct {
	Path     string `json:"path"`
	Hash     string `json:"hash"`
	Tx       uint64 `json:"tx"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Exec     bool   `json:"executable"`
	Target   string `json:"target"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
	Hidden   bool   `json:"hidden_text"`
	// Los pone el recorte de jh cuando se pide un tramo.
	Desde int `json:"from_line"`
	Hasta int `json:"to_line"`
	Total int `json:"total_lines"`
}

func (p *peticion) archivoVer() error {
	// Con JH_PROYECTO y varios archivos no se escribe el proyecto: «main.go» o «a.go:3» no tienen forma de serlo.
	if dicho := p.e.Var(variableProyecto); dicho != "" && !reProyecto.MatchString(p.args[0]) {
		p.args = append([]string{dicho}, p.args...)
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	pedidos := make([]archivoPedido, 0, len(p.args)-1)
	for _, a := range p.args[1:] {
		x, err := pedidoDe(a)
		if err != nil {
			return err
		}
		pedidos = append(pedidos, x)
	}
	if v := p.valores["lineas"]; v != "" {
		if len(pedidos) != 1 || pedidos[0].desde != 0 {
			return uso("--lineas es para un solo archivo; con varios, di el tramo en cada uno: ruta:12-30.")
		}
		if pedidos[0].desde, pedidos[0].hasta, err = tramoLineas(v); err != nil {
			return err
		}
	}
	q := url.Values{}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	if destino, ok := p.valores["a"]; ok {
		if len(pedidos) != 1 || pedidos[0].desde != 0 {
			return uso("--a guarda un archivo entero: di uno solo y sin tramo.")
		}
		q.Set("path", pedidos[0].ruta)
		return p.archivoGuardar(base, destino, q)
	}
	desdeCambio, comparar := p.valores["si-cambio-desde"]
	if comparar && len(pedidos) != 1 {
		return uso("--si-cambio-desde es para un solo archivo.")
	}
	if len(pedidos) == 1 {
		f, datos, err := p.pedirTramo(base, q, pedidos[0])
		if err != nil {
			return err
		}
		if comparar {
			igual, err := p.archivoSigueIgual(base, q, pedidos[0].ruta, desdeCambio, f)
			if err != nil {
				return err
			}
			if igual && !p.json() {
				// Por la salida de errores: la salida es el archivo, y aquí no hay nada que escribir en él.
				fmt.Fprintf(p.err, p.tr("Sin cambios desde @%s: no se repite (ahora va en @%s).\n"), linea(strings.TrimPrefix(desdeCambio, "@")), n10(f.Tx))
				return nil
			}
			if igual {
				if datos, err = json.Marshal(map[string]any{"path": f.Path, "tx": f.Tx, "hash": f.Hash, "unchanged": true}); err != nil {
					return err
				}
			}
		}
		if err := pintarRespuesta(p, datos, func(archivoLeido) { p.pintarArchivo(f) }); err != nil {
			return err
		}
		// Va por la salida de errores: la salida es el archivo y puede ir a parar a otro.
		if f.Tx > 0 && !p.json() {
			fmt.Fprintf(p.err, p.tr("Leído en @%s%s.\n"), n10(f.Tx), p.paraEscribir())
		}
		return nil
	}
	return p.archivosVer(base, q, pedidos)
}

// archivoSigueIgual dice si el archivo en `desde` es el mismo que f. Que entonces no existiera (o no cupiera) es que cambió.
func (p *peticion) archivoSigueIgual(base string, q url.Values, ruta, desde string, f archivoLeido) (bool, error) {
	ref, _, err := cambioOMarcador(strings.TrimPrefix(desde, "@"), "--si-cambio-desde")
	if err != nil {
		return false, err
	}
	antes := url.Values{"path": {ruta}, "ref": {ref}}
	if v := q.Get("trunk"); v != "" {
		antes.Set("trunk", v)
	}
	if f.Total > 0 { // para comparar la huella basta una línea, y así vale con uno que no cabe entero
		antes.Set("lines", "1-1")
	}
	datos, err := p.api(http.MethodGet, base+"/file", antes, nil)
	if err != nil {
		var x *falla
		if errors.As(err, &x) && (x.salida == salidaNoExiste || x.estado == http.StatusUnprocessableEntity) {
			return false, nil
		}
		return false, err
	}
	var v archivoLeido
	if json.Unmarshal(datos, &v) != nil {
		return false, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	return f.Hash != "" && v.Hash == f.Hash && v.Exec == f.Exec && v.Kind == f.Kind, nil
}

// archivosVer lee varios archivos, todos en el mismo @N. Lo que no existe se dice y se sigue con los demás.
func (p *peticion) archivosVer(base string, q url.Values, pedidos []archivoPedido) error {
	type fallido struct {
		Path    string `json:"path"`
		Message string `json:"message"`
	}
	leidos, fallidos := []json.RawMessage{}, []fallido{}
	var tx uint64
	for _, a := range pedidos {
		f, datos, err := p.pedirTramo(base, q, a)
		if err != nil {
			var x *falla
			if !errors.As(err, &x) || x.salida != salidaNoExiste && x.estado != http.StatusUnprocessableEntity {
				return err
			}
			fallidos = append(fallidos, fallido{a.ruta, x.msg})
			fmt.Fprintf(p.err, "%s: %s\n", linea(a.ruta), x.msg)
			continue
		}
		if tx == 0 && f.Tx > 0 {
			tx = f.Tx
			q.Set("ref", n10(tx)) // lo que entre mientras tanto no mezcla dos puntas
		}
		leidos = append(leidos, datos)
		if p.json() {
			continue
		}
		cuanto := strconv.Itoa(len(lineasDe(f.Content))) + p.tr(" líneas")
		if f.Desde > 0 {
			cuanto = p.tr("líneas ") + strconv.Itoa(f.Desde) + "-" + strconv.Itoa(f.Hasta) + " de " + strconv.Itoa(f.Total)
		}
		if f.Target != "" || f.Encoding != "utf-8" {
			cuanto = ""
		}
		p.di("== %s", partes(linea(a.ruta), cuanto))
		p.pintarArchivo(f)
	}
	if p.json() {
		datos, err := json.Marshal(map[string]any{"tx": tx, "files": leidos, "errors": fallidos})
		if err != nil {
			return err
		}
		if err := pintarRespuesta(p, datos, func(struct{}) {}); err != nil {
			return err
		}
	} else if tx > 0 {
		fmt.Fprintf(p.err, p.tr("Leído en @%s%s.\n"), n10(tx), p.paraEscribir())
	}
	if len(fallidos) > 0 {
		return fallo(salidaNoExiste, fmt.Sprintf("No se pudieron leer %d de %d archivos (arriba dice por qué).", len(fallidos), len(pedidos)))
	}
	return nil
}

// pedirTramo lee un archivo y deja el contenido y el JSON en las líneas pedidas.
func (p *peticion) pedirTramo(base string, q url.Values, a archivoPedido) (f archivoLeido, datos []byte, err error) {
	q.Set("path", a.ruta)
	datos, err = p.api(http.MethodGet, base+"/file", q, nil)
	var grande *falla
	if a.desde > 0 && errors.As(err, &grande) && strings.Contains(string(grande.json), `"too_large"`) { // no cabe entero: el tramo lo corta el servidor
		q.Set("lines", strconv.Itoa(a.desde)+"-"+strconv.Itoa(a.hasta))
		datos, err = p.api(http.MethodGet, base+"/file", q, nil)
		q.Del("lines")
	}
	if err != nil {
		return f, nil, conPista(err, p.pistaRuta(p.args[0], a.ruta))
	}
	entendido := func() error {
		if json.Unmarshal(datos, &f) != nil {
			return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
		}
		return nil
	}
	if err := entendido(); err != nil {
		return f, nil, err
	}
	if a.desde == 0 || f.Target != "" || f.Encoding != "utf-8" {
		return f, datos, nil
	}
	if f.Desde > 0 { // ya viene recortado
		if a.desde > f.Total {
			return f, nil, fallo(salidaNoExiste, fmt.Sprintf("%s tiene %d líneas: no hay línea %d.", linea(a.ruta), f.Total, a.desde))
		}
		if f.Hasta < min(a.hasta, f.Total) {
			fmt.Fprintf(p.err, p.tr("%s llega hasta la línea %d: sigue desde la %d.\n"), linea(a.ruta), f.Hasta, f.Hasta+1)
		}
		return f, datos, nil
	}
	todas := lineasDe(f.Content)
	if a.desde > len(todas) {
		return f, nil, fallo(salidaNoExiste, fmt.Sprintf("%s tiene %d líneas: no hay línea %d.", linea(a.ruta), len(todas), a.desde))
	}
	tramo, ultima := tramoDe(todas, a.desde, a.hasta)
	contenido := strings.Join(tramo, "\n")
	if ultima < len(todas) || strings.HasSuffix(f.Content, "\n") {
		contenido += "\n"
	}
	datos, err = recortaJSON(datos, func(v map[string]any) error {
		v["content"], v["from_line"], v["to_line"], v["total_lines"] = contenido, a.desde, ultima, len(todas)
		return nil
	})
	if err != nil {
		return f, nil, err
	}
	return f, datos, entendido()
}

func (p *peticion) pintarArchivo(f archivoLeido) {
	switch {
	case f.Target != "":
		p.di("Es un enlace a %s.", linea(f.Target))
	case f.Encoding != "utf-8":
		p.di("No es texto (%d B). Guárdalo con --a ARCHIVO.", f.Size)
	default:
		p.escondido(f.Hidden)
		// El contenido es de otra persona: el filtro de salida le quita los caracteres de control.
		texto := strings.TrimSuffix(f.Content, "\n")
		if p.marcas["numeros"] && f.Content != "" {
			texto = strings.Join(numeradas(lineasDe(f.Content), max(f.Desde, 1)), "\n")
		}
		p.di("%s", texto)
	}
}

// tramoLineas lee «12» o «12-30»; sin nada, desde 0 (todo).
func tramoLineas(v string) (desde, hasta int, err error) {
	if v == "" {
		return 0, 0, nil
	}
	a, b, varias := strings.Cut(v, "-")
	desde, errA := strconv.Atoi(a)
	hasta, errB := desde, error(nil)
	if varias {
		hasta, errB = strconv.Atoi(b)
	}
	if errA != nil || errB != nil || desde < 1 || hasta < desde {
		return 0, 0, uso("--lineas es un número de línea o un tramo, como 12 o 12-30")
	}
	return desde, hasta, nil
}

// archivoGuardar baja los bytes tal cual a un archivo nuevo.
func (p *peticion) archivoGuardar(base, destino string, q url.Values) error {
	if p.json() {
		return uso("--a y --json no van juntos.")
	}
	noSeGuardo := fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	if _, err := os.Lstat(destino); !os.IsNotExist(err) {
		return noSeGuardo
	}
	q.Set("format", "raw")
	ctx, cancel := context.WithTimeout(p.ctx, plazoBajada)
	defer cancel()
	res, err := p.pedirArchivo(ctx, base+"/file?"+q.Encode()) // según llega: un archivo grande no cabe en una respuesta
	if err != nil {
		return err
	}
	defer res.Body.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destino), ".jh-bajando-*")
	if err != nil {
		return noSeGuardo
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(res.Body, maxArchivoCodigo))
	if err != nil {
		return fallo(salidaServidor, "La descarga se cortó: no se guardó nada.")
	}
	huella := hex.EncodeToString(sum.Sum(nil))
	// El servidor la manda con los archivos que caben en una respuesta.
	if dicha := res.Header.Get("X-Checksum-Sha256"); dicha != "" && !strings.EqualFold(dicha, huella) {
		return fallo(salidaServidor, "Lo que llegó no coincide con su SHA-256: no se guardó.")
	}
	if tmp.Chmod(0o644) != nil || tmp.Close() != nil {
		return fallo(salidaOtro, "No se pudo escribir "+linea(destino)+".")
	}
	// Link, a diferencia de Rename, falla si el nombre apareció mientras tanto.
	if err := os.Link(tmp.Name(), destino); err != nil {
		return noSeGuardo
	}
	leido := ""
	if tx, err := strconv.ParseUint(res.Header.Get("X-Jig-Tx"), 10, 64); err == nil {
		leido = p.tr(", leído en @") + n10(tx) + p.paraEscribir()
	}
	p.di("Guardado en %s (%d B)%s.", linea(destino), n, leido)
	fmt.Fprintf(p.err, "SHA-256: %s\n", huella)
	return nil
}

func (p *peticion) autoria() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	p.tramoDeLaRuta()
	q := url.Values{"path": {p.args[1]}}
	if p.marcas["sin-formato"] {
		q.Set("skip_formatting", "true")
	}
	p.troncoLeido(q)
	if err := p.refCambio(q); err != nil {
		return err
	}
	desde, hasta, err := tramoLineas(p.valores["lineas"])
	if err != nil {
		return err
	}
	var recorta func(map[string]any) error
	if desde > 0 {
		recorta = func(v map[string]any) error { return recortaAutoria(v, p.args[1], desde, hasta) }
	}
	return conPista(leerRecortado(p, base+"/blame", q, recorta, func(b struct {
		Ranges []struct {
			From      int     `json:"from"`
			To        int     `json:"to"`
			Tx        *uint64 `json:"tx"`
			Agent     string  `json:"agent"`
			GitAuthor string  `json:"git_author"`
			Human     *string `json:"human"`
			Motive    string  `json:"motive"`
			MovedIn   *uint64 `json:"moved_in"`
			MovedFrom string  `json:"moved_from"`
			Back      *uint64 `json:"restored_in"`
			Undid     uint64  `json:"reverted_change"`
			firmado.Otros
		} `json:"ranges"`
		Truncated bool `json:"truncated"`
		Partial   bool `json:"partial"`
		Authors   []struct {
			Agent string `json:"agent"`
			Lines int    `json:"lines"`
		} `json:"authors"`
	}) {
		if len(b.Ranges) == 0 {
			p.di("Ese archivo no tiene líneas.")
		}
		var motivos []string
		vistos := map[uint64]bool{}
		if len(b.Authors) > 1 && !p.marcas["breve"] {
			reparto := make([]string, len(b.Authors))
			for i, a := range b.Authors {
				reparto[i] = linea(a.Agent) + " " + strconv.Itoa(a.Lines)
			}
			p.di("Líneas por agente: %s", strings.Join(reparto, ", "))
		}
		for _, r := range b.Ranges {
			tramo := strconv.Itoa(r.From)
			if r.To != r.From {
				tramo += "-" + strconv.Itoa(r.To)
			}
			cambio, persona := p.tr("sin cambio conocido"), ""
			if r.Tx != nil {
				cambio = "@" + n10(*r.Tx)
			}
			if r.Human != nil && *r.Human != r.Agent {
				persona = linea(*r.Human)
			}
			movido := ""
			if r.MovedIn != nil {
				movido = p.tr("movido en @") + n10(*r.MovedIn) + " desde " + linea(r.MovedFrom)
			}
			if r.Back != nil {
				movido = p.tr("volvió con la reversión @") + n10(*r.Back) + " (deshizo @" + n10(r.Undid) + ")"
			}
			quien := linea(r.Junto(r.Agent))
			if r.GitAuthor != "" { // subido desde git: quien lo escribió, no quien lo subió
				quien = fmt.Sprintf(p.tr("autor en git: %s"), linea(r.GitAuthor))
			}
			if !p.marcas["breve"] {
				p.di("%s", partes(tramo, cambio, quien, persona, p.motivoCorto(r.Motive), movido))
				continue
			}
			// Cada cambio se cuenta una vez, al final: un archivo repite los mismos en muchos tramos.
			p.di("%s", partes(tramo, cambio, movido))
			if r.Tx != nil && !vistos[*r.Tx] {
				vistos[*r.Tx] = true
				motivos = append(motivos, partes(cambio, quien, persona, p.motivoCorto(r.Motive)))
			}
		}
		if len(motivos) > 0 {
			p.di("Cambios:\n%s", strings.Join(motivos, "\n"))
		}
		if b.Truncated {
			p.di("Falta parte: el archivo tiene demasiada historia para darla entera.")
		}
		if b.Partial {
			p.di("No se terminó de seguir lo movido y lo revertido: algunas líneas pueden salir a nombre de quien las movió o revirtió. Repite en unos segundos.")
		}
	}), p.pistaRuta(p.args[0], p.args[1]))
}

// recortaAutoria deja los tramos de las líneas pedidas. El reparto por agente es del archivo entero: se quita.
func recortaAutoria(v map[string]any, ruta string, desde, hasta int) error {
	if total := entero(v["lines"]); desde > total {
		return fallo(salidaNoExiste, fmt.Sprintf("%s tiene %d líneas: no hay línea %d.", linea(ruta), total, desde))
	}
	tramos, _ := v["ranges"].([]any)
	dentro := []any{}
	for _, t := range tramos {
		r, ok := t.(map[string]any)
		if !ok || entero(r["to"]) < desde || entero(r["from"]) > hasta {
			continue
		}
		r["from"], r["to"] = max(entero(r["from"]), desde), min(entero(r["to"]), hasta)
		dentro = append(dentro, r)
	}
	v["ranges"], v["from_line"], v["to_line"] = dentro, desde, min(hasta, entero(v["lines"]))
	delete(v, "authors")
	return nil
}

func (p *peticion) comparar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	var puntos [2]uint64
	var troncos [2]string
	for i, clave := range []string{"from", "to"} {
		tronco, cambio, conTronco := strings.Cut(p.args[i+1], "@") // @N, N o tronco@N
		if !conTronco {
			tronco, cambio = "", p.args[i+1]
		}
		ref, n, err := cambioOMarcador(cambio, "El cambio")
		if err != nil {
			return err
		}
		puntos[i] = n
		q.Set(clave, ref)
		troncos[i] = cmp.Or(tronco, p.valores["tronco"], "principal")
		if tronco != "" {
			q.Set(clave+"_trunk", tronco)
		}
	}
	if troncos[0] == troncos[1] && puntos[0] >= puntos[1] && puntos[1] > 0 {
		return uso("El primer cambio tiene que ser anterior al segundo: comparar " + linea(p.args[0]) + " " + linea(p.args[2]) + " " + linea(p.args[1]) + ".")
	}
	recortado, err := p.recorte(q)
	if err != nil {
		return err
	}
	if !p.marcas["diff"] && !recortado {
		q.Set("stat", "true")
	}
	if v := strings.Trim(p.valores["ruta"], "/"); v != "" {
		q.Set("path", v)
	}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	tope := 0
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return err
		}
		tope = int(n)
	}
	var recorta func(map[string]any) error // con --json; el texto cuenta todos y enseña los primeros
	if tope > 0 && p.json() {
		recorta = func(v map[string]any) error {
			if archivos, _ := v["files"].([]any); len(archivos) > tope {
				v["files"], v["files_total"] = archivos[:tope], len(archivos)
			}
			return nil
		}
	}
	return leerRecortado(p, base+"/compare", q, recorta, func(d struct {
		Files []struct {
			Path    string `json:"path"`
			OldPath string `json:"old_path"`
			Op      string `json:"op"`
			Added   int    `json:"added"`
			Removed int    `json:"removed"`
			Note    string `json:"note"`
			Diff    string `json:"diff"`
			Hidden  int    `json:"hidden_lines"`
			Only    bool   `json:"space_only"`
		} `json:"files"`
		Added   int `json:"added"`
		Removed int `json:"removed"`
		History *struct {
			OnlyTo        []cambioDeLinea `json:"only_to"`
			OnlyToTotal   int             `json:"only_to_total"`
			OnlyFrom      []cambioDeLinea `json:"only_from"`
			OnlyFromTotal int             `json:"only_from_total"`
		} `json:"history"`
	}) {
		solo := strings.Trim(p.valores["ruta"], "/")
		vistos, mas, menos := 0, 0, 0
		for _, f := range d.Files {
			if solo != "" && !enRuta(f.Path, solo) && !enRuta(f.OldPath, solo) {
				continue
			}
			vistos, mas, menos = vistos+1, mas+f.Added, menos+f.Removed
			if tope > 0 && vistos > tope {
				continue
			}
			ruta := linea(f.Path)
			if f.OldPath != "" {
				ruta += " (antes " + linea(f.OldPath) + ")"
			}
			p.di("%s", partes(linea(f.Op), ruta, "+"+strconv.Itoa(f.Added)+" -"+strconv.Itoa(f.Removed), linea(f.Note), p.notaEspacios(f.Hidden, f.Only)))
			p.cuerpo(f.Diff)
		}
		if solo == "" {
			mas, menos = d.Added, d.Removed
		}
		if tope > 0 && vistos > tope {
			p.di("y %d archivos más: sube --limite o acota con --ruta.", vistos-tope)
		}
		p.di("%d archivos, +%d -%d", vistos, mas, menos)
		if h := d.History; h != nil && solo == "" {
			p.cambiosDeLinea(p.args[2], h.OnlyTo, h.OnlyToTotal)
			p.cambiosDeLinea(p.args[1], h.OnlyFrom, h.OnlyFromTotal)
		}
	})
}

// cambioDeLinea es un cambio que solo tiene un lado al comparar dos troncos.
type cambioDeLinea struct {
	Trunk  string `json:"trunk"`
	Tx     uint64 `json:"tx"`
	Agent  string `json:"agent"`
	Motive string `json:"motive"`
	SameAs string `json:"same_as"`
}

func (p *peticion) cambiosDeLinea(lado string, cambios []cambioDeLinea, total int) {
	if total == 0 {
		return
	}
	p.di("Solo en %s (%d):", linea(lado), total)
	for _, c := range cambios {
		igual := ""
		if c.SameAs != "" {
			igual = p.tr("lo mismo que ") + linea(c.SameAs)
		}
		p.di("  %s", partes(linea(c.Trunk)+"@"+strconv.FormatUint(c.Tx, 10), linea(c.Agent), p.motivoCorto(c.Motive), igual))
	}
	if total > len(cambios) {
		p.di("  y %d más.", total-len(cambios))
	}
}

// enRuta dice si archivo es ruta o cuelga de ella.
func enRuta(archivo, ruta string) bool {
	return archivo == ruta || strings.HasPrefix(archivo, ruta+"/")
}
