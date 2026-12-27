package jigd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/tapado"
)

// Projects lista los proyectos que jigd conoce.
// ProjectIDs son los proyectos de jig y, si jig los da, sus identificadores.
func (c *Client) ProjectIDs(ctx context.Context) (names []string, ids map[string]string, err error) {
	var out struct {
		Projects []string          `json:"projects"`
		IDs      map[string]string `json:"ids"` // vacío con un jig que no da identificadores
	}
	err = c.Call(ctx, "projects", nil, &out)
	return out.Projects, out.IDs, err
}

func (c *Client) Projects(ctx context.Context) ([]string, error) {
	var out struct {
		Projects []string `json:"projects"`
	}
	if err := c.Call(ctx, "projects", nil, &out); err != nil {
		return nil, err
	}
	return out.Projects, nil
}

// Log devuelve hasta limit registros del tronco, del más nuevo al más viejo, dentro de [from, to] si se dan.
func (c *Client) Log(ctx context.Context, project string, from, to uint64, limit int) (LogResult, error) {
	args := map[string]any{"project": project, "limit": limit}
	if from > 0 {
		args["from"] = from
	}
	if to > 0 {
		args["to"] = to
	}
	var out LogResult
	err := c.Call(ctx, "log", args, &out)
	return out, err
}

// LogFiltered filtra por ruta, agente o desde cuándo (por ejemplo "2h"); no se combina con from/to.
func (c *Client) LogFiltered(ctx context.Context, project, path, agent, since string, limit int) (LogResult, error) {
	args := map[string]any{"project": project, "limit": limit}
	if path != "" {
		args["path"] = path
	}
	if agent != "" {
		args["agent"] = agent
	}
	if since != "" {
		args["since"] = since
	}
	var out LogResult
	err := c.Call(ctx, "log", args, &out)
	return out, err
}

// Show devuelve la ficha de @tx.
func (c *Client) Show(ctx context.Context, project string, tx uint64) (Show, error) {
	var out Show
	err := c.Call(ctx, "show", map[string]any{"project": project, "tx": tx}, &out)
	return out, err
}

// DiffStat devuelve la lista de archivos de @tx con sus líneas +/-, sin texto.
func (c *Client) DiffStat(ctx context.Context, project string, tx uint64) (Diff, error) {
	var out Diff
	err := c.Call(ctx, "diff", map[string]any{"project": project, "tx": tx, "stat": true}, &out)
	return out, err
}

// AllChanges son todos los archivos de un @N con la forma de `show`, que lista como mucho 1000. Si cortó la lista se piden a
// `diff` con stat; como `show` no junta renombres, uno sale como borrado y alta. A los que `show` no traía les falta el tamaño (-1).
func (c *Client) AllChanges(ctx context.Context, project string, show Show) ([]Change, error) {
	if show.Files <= len(show.Changes) {
		return show.Changes, nil
	}
	diff, err := c.DiffStat(ctx, project, show.Tx)
	if err != nil {
		return nil, err
	}
	sizes := make(map[string]int64, len(show.Changes))
	for _, ch := range show.Changes {
		sizes[ch.Path] = ch.Size
	}
	out := make([]Change, 0, len(diff.Files))
	add := func(op, path string) {
		size, ok := sizes[path]
		if !ok {
			size = -1
		}
		out = append(out, Change{Op: op, Path: path, Size: size})
	}
	for _, f := range diff.Files {
		if f.Op == "rename" {
			add("delete", f.OldPath)
			add("add", f.Path)
			continue
		}
		add(f.Op, f.Path)
	}
	slices.SortFunc(out, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// StatHead es `diff` con stat para enseñar solo las primeras limit filas; tx es un @N o un rango (RangeSpec). Added, Removed y
// Matching son de todo el cambio, así que len(Files) < Matching es una lista recortada. Un jig que no sabe de limit contesta la
// lista entera. No sirve a quien necesite todos los archivos (índices, reglas, uniones): para eso, DiffStat.
func (c *Client) StatHead(ctx context.Context, project string, tx any, path string, limit int) (Diff, error) {
	args := map[string]any{"project": project, "tx": tx, "stat": true, "limit": limit}
	if path != "" {
		args["path"] = path
	}
	var out Diff
	err := c.Call(ctx, "diff", args, &out)
	if out.FilesTotal != nil {
		out.Matching = *out.FilesTotal
	} else {
		out.Matching = max(out.Matching, len(out.Files))
	}
	return out, err
}

// DiffTx devuelve el diff con texto de @tx; path limita a un archivo.
func (c *Client) DiffTx(ctx context.Context, project string, tx uint64, path string) (Diff, error) {
	args := map[string]any{"project": project, "tx": tx}
	if path != "" {
		args["path"] = path
	}
	var out Diff
	err := c.Call(ctx, "diff", args, &out)
	return out, err
}

// RangeSpec arma el argumento `tx` de un rango: "@A..@B" (to 0 es hasta la punta, from 0 es el árbol vacío).
func RangeSpec(from, to uint64) string {
	if to == 0 {
		return fmt.Sprintf("@%d..", from)
	}
	return fmt.Sprintf("@%d..@%d", from, to)
}

// DiffRange devuelve la diferencia neta entre los árboles de @from y @to (from 0 es el árbol vacío). Con stat la lista llega
// entera: si jig la parte en páginas, se recorren.
func (c *Client) DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (Diff, error) {
	args := map[string]any{"project": project, "tx": RangeSpec(from, to), "stat": stat}
	if path != "" {
		args["path"] = path
	}
	var out Diff
	err := c.Call(ctx, "diff", args, &out)
	for from := 0; err == nil && stat && out.Next != nil; {
		if *out.Next <= from {
			return out, fmt.Errorf("jig: el diff de %s no avanza de página (%d)", args["tx"], *out.Next) // idioma: no, registro y API
		}
		from = *out.Next
		args["all"], args["from"] = true, from
		var page Diff
		err = c.Call(ctx, "diff", args, &page)
		out.Files, out.Next = append(out.Files, page.Files...), page.Next
	}
	return out, err
}

// Cat describe un archivo de @tx (tx 0 es la punta del tronco).
func (c *Client) Cat(ctx context.Context, project string, tx uint64, path string) (CatInfo, error) {
	args := map[string]any{"project": project, "path": path}
	if tx > 0 {
		args["tx"] = tx
	}
	var out CatInfo
	err := c.Call(ctx, "cat", args, &out)
	// Sobre una carpeta jig no contesta `kind: dir` sino NotFound (J6 en docs/PETICIONES-A-JIG.md): se confirma con `tree`, que
	// solo lista carpetas.
	var e *Error
	if path != "" && errors.As(err, &e) && (e.Code == "NotFound" || e.Code == "Unsupported") {
		if t, terr := c.TreePage(ctx, project, tx, path, 1, ""); terr == nil {
			return CatInfo{Tx: t.Tx, Path: path, Kind: "dir"}, nil
		}
	}
	return out, err
}

// ReadFile lee en línea el contenido de un archivo de @tx (`cat` con inline, P4); maxBytes es el tope (0 es 64 MiB).
func (c *Client) ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, CatInfo, error) {
	if maxBytes <= 0 {
		maxBytes = maxServe
	}
	return c.readInline(ctx, project, tx, path, maxBytes)
}

// Folders devuelve el enjambre: las carpetas de trabajo y el estado del tronco.
func (c *Client) Folders(ctx context.Context, project string) (Folders, error) {
	var out Folders
	err := c.Call(ctx, "folders", map[string]any{"project": project}, &out)
	for i := range out.Folders {
		out.Folders[i].fromPresence()
		for _, t := range []*string{out.Folders[i].Task, out.Folders[i].Subtask} {
			if t != nil {
				*t = tapado.Texto(*t)
			}
		}
	}
	return out, err
}

// VerifyStatus devuelve el estado del verificador: @verde, incidente y reversiones.
func (c *Client) VerifyStatus(ctx context.Context, project string) (VerifyStatus, error) {
	var out VerifyStatus
	err := c.Call(ctx, "verify_status", map[string]any{"project": project}, &out)
	out.Held = porDecidir(out.Held, out.Reverts)
	return out, err
}

// maxAllBytes es el tope de texto de diff que DiffAll junta antes de rendirse.
const maxAllBytes = 48 << 20

// DiffLight es el diff para mirarlo en la web: todos los archivos (o los de path) con sus líneas +/- y el texto solo de los
// primeros, porque jig corta a 120 KB por respuesta. Los que llegan sin texto se piden de uno en uno con DiffPath; así un cambio
// enorme (una importación son decenas de megas) no viaja entero.
func (c *Client) DiffLight(ctx context.Context, project string, tx any, path string) (Diff, error) {
	args := map[string]any{"project": project, "tx": tx}
	if path != "" {
		args["path"] = path
	}
	var out Diff
	err := c.Call(ctx, "diff", args, &out)
	return out, err
}

// DiffPath devuelve el diff completo de un archivo (todas las páginas de `all`) de @tx o de un rango.
func (c *Client) DiffPath(ctx context.Context, project string, tx any, path string) (Diff, error) {
	return c.diffAll(ctx, project, tx, path)
}

// DiffAll devuelve el diff completo (todas las páginas de `all`) de @tx o de un rango (RangeSpec). Si el texto pasa del tope,
// los archivos que faltan llegan sin diff y con una nota.
func (c *Client) DiffAll(ctx context.Context, project string, tx any) (Diff, error) {
	return c.diffAll(ctx, project, tx, "")
}

func (c *Client) diffAll(ctx context.Context, project string, tx any, path string) (Diff, error) {
	var total Diff
	var size int
	next := 0
	for {
		args := map[string]any{"project": project, "tx": tx, "all": true, "from": next}
		if path != "" {
			args["path"] = path
		}
		var page Diff
		if err := c.Call(ctx, "diff", args, &page); err != nil {
			return total, err
		}
		if total.Label.Kind == "" {
			total.Label = page.Label
			total.Matching = page.Matching
			total.Added, total.Removed = page.Added, page.Removed // los totales del diff entero, no de la página
			total.RenameLimit = page.RenameLimit
		}
		for _, f := range page.Files {
			size += len(f.Diff)
			if size > maxAllBytes {
				f.Diff = ""
				f.Note, f.NoteCode = "diff omitido por tamaño", NoteTooLarge // idioma: no, registro y API
			}
			total.Files = append(total.Files, f)
		}
		if page.Next == nil {
			break
		}
		if *page.Next <= next {
			return total, fmt.Errorf("jig: el diff de %v no avanza de página (%d)", tx, *page.Next) // idioma: no, registro y API
		}
		next = *page.Next
	}
	total.Shown = len(total.Files)
	return total, nil
}
