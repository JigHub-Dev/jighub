package terminal

// `jh gasto importar`: suma por día y modelo lo que dicen los registros locales de Claude Code de las sesiones de unas
// carpetas, y pone el @N a lo que se sabe de qué cambio fue (gasto_cambios.go). Las rutas solo se usan aquí, para elegir qué
// se cuenta: al servidor van el día, el modelo, las cifras, el @N y una clave con un identificador al azar (nada del nombre
// de la máquina). Sin --enviar no se manda gasto: si hay algún @N que comprobar, solo se lee la lista de cambios.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	loteGasto     = 500
	archivoIDAzar = "gasto-id"
)

var (
	reModeloAjeno = regexp.MustCompile(`[^A-Za-z0-9._:/-]`)
	reIDAzar      = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

type usoClaude struct {
	Input      int64 `json:"input_tokens"`
	Output     int64 `json:"output_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
}

type lineaClaude struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
	RequestID string `json:"requestId"`
	Message   struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Usage   *usoClaude      `json:"usage"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type respuestaClaude struct {
	dia, modelo string
	uso         usoClaude
	tramo       *tramoClaude // nil: fuera de toda tarea de jig
}

// dentroDe dice si carpeta es una de las raíces o cuelga de ella.
func dentroDe(carpeta string, raices []string) bool {
	carpeta = filepath.Clean(carpeta)
	return slices.ContainsFunc(raices, func(r string) bool {
		return carpeta == r || strings.HasPrefix(carpeta, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator))
	})
}

// leerGastoClaude lee los registros de `dir` (con sus subcarpetas, donde están los subagentes). Una respuesta se repite en
// varias líneas y en varios archivos: cuenta una vez por message.id y requestId, con la cifra mayor de cada campo. Devuelve
// las entradas por día, modelo y tramo de tarea (con su @N aún sin comprobar), sin clave, y cuántos archivos no se pudieron
// leer.
func leerGastoClaude(dir string, raices []string) ([]gastoEntrada, int, error) {
	vistas := map[string]*respuestaClaude{}
	sinLeer, sueltas := 0, 0
	tramos := map[string]*tramoClaude{}
	err := filepath.WalkDir(dir, func(ruta string, d fs.DirEntry, err error) error {
		if err != nil {
			if ruta == dir {
				return err
			}
			sinLeer++
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		f, err := os.Open(ruta)
		if err != nil {
			sinLeer++
			return nil
		}
		defer f.Close()
		conv := &conversacionClaude{tramos: tramos, ordenes: map[string]ordenJigClaude{}}
		r := bufio.NewReaderSize(f, 1<<16)
		for {
			raw, err := r.ReadBytes('\n')
			var l lineaClaude
			// Las respuestas traen "usage"; lo que contesta una orden de jig pendiente, "tool_result".
			interesa := bytes.Contains(raw, []byte(`"usage"`)) || len(conv.ordenes) > 0 && bytes.Contains(raw, []byte(`"tool_result"`))
			if interesa && json.Unmarshal(raw, &l) == nil {
				cuando, terr := time.Parse(time.RFC3339Nano, l.Timestamp)
				if terr == nil && l.Type == "assistant" && l.Message.Usage != nil && l.Cwd != "" && dentroDe(l.Cwd, raices) {
					clave := l.Message.ID + "\x00" + l.RequestID
					if l.Message.ID == "" { // sin identificador no se puede saber si está repetida
						sueltas++
						clave = "\x00" + ruta + "\x00" + hex.EncodeToString([]byte{byte(sueltas >> 24), byte(sueltas >> 16), byte(sueltas >> 8), byte(sueltas)})
					}
					x := vistas[clave]
					if x == nil {
						modelo := reModeloAjeno.ReplaceAllString(l.Message.Model, "-")
						if len(modelo) > 64 {
							modelo = modelo[:64]
						}
						if modelo == "" {
							modelo = "desconocido"
						}
						x = &respuestaClaude{dia: cuando.Local().Format(time.DateOnly), modelo: modelo, tramo: conv.tramo}
						vistas[clave] = x
					}
					u := *l.Message.Usage
					x.uso = usoClaude{Input: max(x.uso.Input, u.Input), Output: max(x.uso.Output, u.Output),
						CacheWrite: max(x.uso.CacheWrite, u.CacheWrite), CacheRead: max(x.uso.CacheRead, u.CacheRead)}
				}
				if terr == nil {
					conv.leer(l.Message.Content, cuando) // después de contar: la respuesta que pide el land es de su tramo
				}
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				sinLeer++
				return nil
			}
		}
	})
	if err != nil {
		return nil, 0, err
	}
	sumas := map[[3]string]*gastoEntrada{}
	for _, x := range vistas {
		if x.uso == (usoClaude{}) {
			continue // respuestas inventadas por el programa (errores), sin gasto
		}
		k := [3]string{x.dia, x.modelo, ""}
		if x.tramo != nil {
			k[2] = x.tramo.semilla
		}
		e := sumas[k]
		if e == nil {
			e = &gastoEntrada{Day: x.dia, Model: x.modelo, tramo: x.tramo}
			sumas[k] = e
		}
		e.InputTokens += x.uso.Input
		e.OutputTokens += x.uso.Output
		e.CacheReadTokens += x.uso.CacheRead
		e.CacheWriteTokens += x.uso.CacheWrite
	}
	claves := make([][3]string, 0, len(sumas))
	for k := range sumas {
		claves = append(claves, k)
	}
	slices.SortFunc(claves, func(a, b [3]string) int { return slices.Compare(a[:], b[:]) })
	out := make([]gastoEntrada, len(claves))
	for i, k := range claves {
		out[i] = *sumas[k]
	}
	return out, sinLeer, nil
}

// gastoPorDia junta los tramos en una línea por día y modelo, que es lo que se enseña. entradas viene ordenada.
func gastoPorDia(entradas []gastoEntrada) []gastoEntrada {
	var out []gastoEntrada
	for _, e := range entradas {
		if n := len(out); n > 0 && out[n-1].Day == e.Day && out[n-1].Model == e.Model {
			x := &out[n-1]
			x.InputTokens += e.InputTokens
			x.OutputTokens += e.OutputTokens
			x.CacheReadTokens += e.CacheReadTokens
			x.CacheWriteTokens += e.CacheWriteTokens
			continue
		}
		out = append(out, gastoEntrada{Day: e.Day, Model: e.Model, InputTokens: e.InputTokens, OutputTokens: e.OutputTokens,
			CacheReadTokens: e.CacheReadTokens, CacheWriteTokens: e.CacheWriteTokens})
	}
	return out
}

// ponerClaves da a cada entrada su clave. Lo de fuera de toda tarea va en la del día y modelo, que se manda aunque sea cero:
// si antes se mandó todo ahí, se corrige y no cuenta dos veces. Lo de un tramo va en la suya, la misma entre o no su @N.
func ponerClaves(id string, entradas []gastoEntrada) []gastoEntrada {
	fuera := map[[2]string]bool{}
	for _, e := range entradas {
		if e.tramo == nil {
			fuera[[2]string{e.Day, e.Model}] = true
		}
	}
	var ceros []gastoEntrada
	for i := range entradas {
		e := &entradas[i]
		base := "claude-code:" + id + ":" + e.Day + ":" + e.Model
		e.Key = base
		if e.tramo == nil {
			continue
		}
		suma := sha256.Sum256([]byte(id + "\x00" + e.tramo.semilla))
		e.Key += ":" + hex.EncodeToString(suma[:6])
		if k := [2]string{e.Day, e.Model}; !fuera[k] {
			fuera[k] = true
			ceros = append(ceros, gastoEntrada{Key: base, Day: e.Day, Model: e.Model})
		}
	}
	return append(entradas, ceros...)
}

// resumenCambios dice cuánto del gasto leído lleva @N y cuáles.
func resumenCambios(entradas []gastoEntrada) string {
	var con, sin int64
	vistos := map[uint64]bool{}
	for _, e := range entradas {
		n := e.InputTokens + e.OutputTokens + e.CacheReadTokens + e.CacheWriteTokens
		if e.Change == 0 {
			sin += n
			continue
		}
		con += n
		vistos[e.Change] = true
	}
	if len(vistos) == 0 {
		return "Ningún gasto lleva @N: solo lo lleva lo gastado entre «jig start» y el «jig land» que entró en este proyecto."
	}
	cambios := make([]uint64, 0, len(vistos))
	for n := range vistos {
		cambios = append(cambios, n)
	}
	slices.Sort(cambios)
	var lista []string
	for _, n := range cambios {
		if len(lista) == 20 {
			lista = append(lista, "…")
			break
		}
		lista = append(lista, "@"+strconv.FormatUint(n, 10))
	}
	return "Con @N: " + strconv.FormatInt(con, 10) + " tokens en " + strconv.Itoa(len(cambios)) + " cambios (" + strings.Join(lista, ", ") +
		"). Sin @N: " + strconv.FormatInt(sin, 10) + "."
}

// raicesGasto son las carpetas cuyas sesiones se cuentan: las de --carpeta o la actual, tal cual y sin enlaces simbólicos.
func (p *peticion) raicesGasto() ([]string, error) {
	lista := []string{"."}
	if v, ok := p.valores["carpeta"]; ok {
		lista = strings.Split(v, ",")
	}
	var out []string
	for _, c := range lista {
		if strings.TrimSpace(c) == "" {
			return nil, uso("--carpeta lleva una o varias carpetas separadas por comas.")
		}
		abs, err := filepath.Abs(c)
		if err != nil {
			return nil, uso("No se entiende una de las carpetas de --carpeta.")
		}
		out = append(out, abs)
		if real, err := filepath.EvalSymlinks(abs); err == nil && real != abs {
			out = append(out, real)
		}
	}
	return out, nil
}

// idGasto es el identificador al azar de esta configuración de jh: hace que repetir un envío reemplace y no sume.
func (p *peticion) idGasto() (string, error) {
	ruta := filepath.Join(p.alm.dir, archivoIDAzar)
	if raw, err := os.ReadFile(ruta); err == nil {
		if id := strings.TrimSpace(string(raw)); reIDAzar.MatchString(id) {
			return id, nil
		}
	}
	if err := p.alm.preparar(); err != nil {
		return "", err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fallo(salidaOtro, "No se pudo generar el identificador.")
	}
	id := hex.EncodeToString(raw)
	if err := os.WriteFile(ruta, []byte(id+"\n"), 0o600); err != nil {
		return "", fallo(salidaOtro, "No se pudo escribir en "+p.alm.dir+".")
	}
	return id, nil
}

func (p *peticion) gastoImportar() error {
	ruta, err := p.gastoRuta()
	if err != nil {
		return err
	}
	raices, err := p.raicesGasto()
	if err != nil {
		return err
	}
	base := p.e.Var("CLAUDE_CONFIG_DIR")
	if base == "" {
		casa, err := os.UserHomeDir()
		if err != nil {
			return fallo(salidaOtro, "No se sabe dónde están los registros de Claude Code: define CLAUDE_CONFIG_DIR.")
		}
		base = filepath.Join(casa, ".claude")
	}
	entradas, sinLeer, err := leerGastoClaude(filepath.Join(base, "projects"), raices)
	if err != nil {
		return fallo(salidaOtro, "No se pudieron leer los registros de "+filepath.Join(base, "projects")+".")
	}
	enviar := p.marcas["enviar"]
	proyecto, err := p.proyecto(0)
	if err != nil {
		return err
	}
	noCoinciden, err := p.confirmarCambios(proyecto+"/changes", entradas)
	if err != nil {
		if enviar {
			return err
		}
		_, _ = io.WriteString(p.err, p.tr("Aviso: no se pudieron comprobar los @N contra el proyecto; se enseña sin ellos.\n"))
	}
	if noCoinciden > 0 {
		_, _ = io.WriteString(p.err, p.tr("Aviso: algunos @N de los registros no coinciden con los de este proyecto (son de otro, o el reloj va mal): van sin @N.\n"))
	}
	for i := range entradas {
		if t := entradas[i].tramo; t != nil {
			entradas[i].Change = t.cambio
		}
	}
	if enviar && len(entradas) > 0 {
		id, err := p.idGasto()
		if err != nil {
			return err
		}
		entradas = ponerClaves(id, entradas)
		for lote := range slices.Chunk(entradas, loteGasto) {
			if _, err := p.api(http.MethodPost, ruta, nil, map[string]any{"entries": lote}); err != nil {
				return err
			}
		}
	}
	if sinLeer > 0 {
		_, _ = io.WriteString(p.err, p.tr("Aviso: hubo registros que no se pudieron leer; las cifras pueden quedar cortas.\n"))
	}
	if p.json() {
		if entradas == nil {
			entradas = []gastoEntrada{}
		}
		datos, err := json.Marshal(map[string]any{"sent": enviar && len(entradas) > 0, "entries": entradas})
		if err != nil {
			return err
		}
		return escribeJSON(p.e.Salida, p.ocultos, datos)
	}
	if len(entradas) == 0 {
		p.di("No hay gasto en los registros de Claude Code de esas carpetas. No se ha mandado nada.")
		return nil
	}
	var total int64
	for _, e := range gastoPorDia(entradas) {
		n := e.InputTokens + e.OutputTokens + e.CacheReadTokens + e.CacheWriteTokens
		total += n
		p.di("%s  %s  %d  (entrada %d, salida %d, caché leída %d, escrita %d)", e.Day, linea(e.Model), n, e.InputTokens, e.OutputTokens, e.CacheReadTokens, e.CacheWriteTokens)
	}
	p.di("Total: %d tokens.", total)
	p.di("%s", resumenCambios(entradas))
	if enviar {
		p.di("Mandado a %s. Se borra con «gasto borrar %s».", linea(p.args[0]), linea(p.args[0]))
		return nil
	}
	p.di("No se ha mandado nada. De esto solo saldrían el día, el modelo, las cifras y el @N. Para mandarlo a %s, repite con --enviar.", linea(p.args[0]))
	return nil
}
