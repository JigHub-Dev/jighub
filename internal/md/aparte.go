package md

// Todo lo que analiza markdown ajeno sale por aquí: en el servidor lo hace un proceso aparte con la memoria y el procesador
// limitados (internal/pintor); en ese proceso, y en las pruebas, se hace aquí mismo.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/pintor"
	"jighub/internal/textos"
)

var (
	// ErrUnavailable es que no se pudo leer un texto. Nunca significa que no tenga nada.
	ErrUnavailable = idioma.NuevoError(textos.EnjambreAgentesTextoSinLeer)
	// ErrUnreadable es que es el propio texto el que no se puede leer: repetirlo no lo arregla.
	ErrUnreadable error = unreadable{}
	// errNotShown acompaña al texto sin formato de lo que no se pudo pintar: como ErrBusy, no se guarda en ninguna caché de
	// arriba (el pintor ya recuerda los que fallan).
	errNotShown = fmt.Errorf("no se pudo mostrar con formato: %w", ErrBusy) // idioma: no
)

type unreadable struct{}

func (unreadable) Error() string        { return textos.EnjambreAgentesTextoIlegible.En(idioma.ES) }
func (unreadable) Texto() idioma.Texto  { return textos.EnjambreAgentesTextoIlegible }
func (unreadable) Is(target error) bool { return target == ErrUnavailable }

// Env son los ajustes del servidor que el pintor necesita. No lleva secretos: las direcciones del proxy de imágenes se firman
// aquí, al recibir el resultado.
type Env struct {
	Origin string
	Images string // marca de las imágenes de fuera; vacía si no hay proxy
}

var (
	imageMark   = func() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }()
	imageMarked = regexp.MustCompile(`https://img\.pintor\.invalid/` + imageMark + `/([A-Za-z0-9_-]*)`)
	unformatted = "No se pudo mostrar con formato." // idioma: no
)

func env() Env {
	var e Env
	if o := origin.Load(); o != nil {
		e.Origin = *o
	}
	if imageProxy.Load() != nil {
		e.Images = imageMark
	}
	return e
}

// apply pone en el proceso pintor los ajustes de la petición. Atiende de una en una.
func (e Env) apply() {
	SetOrigin(e.Origin)
	if e.Images == "" {
		SetImageProxy(nil)
		return
	}
	SetImageProxy(func(u string) string {
		return "https://img.pintor.invalid/" + e.Images + "/" + base64.RawURLEncoding.EncodeToString([]byte(u))
	})
}

func signImages(out string) string {
	return imageMarked.ReplaceAllStringFunc(out, func(m string) string {
		u, err := base64.RawURLEncoding.DecodeString(imageMarked.FindStringSubmatch(m)[1])
		if err != nil {
			return ""
		}
		return html.EscapeString(proxied(string(u)))
	})
}

// painted pide el HTML al pintor. Si no puede, el texto sale tal cual, dicho, y con el enlace al original si se conoce.
func painted[O any](ctx context.Context, op string, src []byte, opts O, source string, local func() (string, error)) (string, error) {
	return paint(src, source, local, func() (string, error) { return pintor.Do(ctx, op, src, opts, local) })
}

// paint es painted con la llamada al pintor ya armada (remote).
func paint(src []byte, source string, local, remote func() (string, error)) (string, error) {
	if !pintor.Active() {
		return local()
	}
	if tooCostly(src) {
		return plain(src, PlainNotice, source), nil
	}
	out, err := remote()
	switch {
	case errors.Is(err, ErrNoColor):
		return signImages(out), err
	case errors.Is(err, pintor.ErrBusy):
		return plain(src, busyNotice, source), ErrBusy // como sin hueco: no se guarda
	case errors.Is(err, pintor.ErrNotPainted):
		return plain(src, unformatted, source), errNotShown
	case err != nil:
		return "", err
	}
	return signImages(out), nil
}

type linkTarget struct {
	Key, Href, Title string
	OK               bool
}

// linkTable es un Linker ya resuelto, para mandarlo al pintor, que no consulta nada.
type linkTable struct {
	Targets    []linkTarget // ordenados por Key: la petición es la clave de la caché y tiene que salir siempre igual
	Org, Proj  string
	HasProject bool
	Auto       []Autolink // referencias automáticas del proyecto (autoenlaces.go)
}

// Autolinks cumple Autolinker.
func (t linkTable) Autolinks() []Autolink { return t.Auto }

func landKey(p string, n uint64) string { return "@" + p + "|" + strconv.FormatUint(n, 10) }
func itemKey(p string, n uint64) string { return "#" + p + "|" + strconv.FormatUint(n, 10) }

func (t linkTable) find(key string) linkTarget {
	i, ok := slices.BinarySearchFunc(t.Targets, key, func(e linkTarget, k string) int { return strings.Compare(e.Key, k) })
	if !ok {
		return linkTarget{}
	}
	return t.Targets[i]
}

func (t linkTable) Land(p string, n uint64) (string, string, bool) {
	v := t.find(landKey(p, n))
	return v.Href, v.Title, v.OK
}

func (t linkTable) Item(p string, n uint64) (string, string, bool) {
	v := t.find(itemKey(p, n))
	return v.Href, v.Title, v.OK
}

func (t linkTable) Mention(name string) (string, bool) {
	v := t.find("m" + name)
	return v.Href, v.OK
}

// localTable es la tabla de un Linker que además dice en qué proyecto se escribe.
type localTable struct{ linkTable }

func (t localTable) Local() (string, string) { return t.Org, t.Proj }

func (t linkTable) linker() Linker {
	if t.HasProject {
		return localTable{t}
	}
	return t
}

func tableOf(ctx context.Context, src []byte, l Linker) (linkTable, error) {
	t := linkTable{}
	if l == nil {
		return t, nil
	}
	if loc, ok := l.(Local); ok {
		t.Org, t.Proj = loc.Local()
		t.HasProject = true
	}
	if a, ok := l.(Autolinker); ok {
		t.Auto = a.Autolinks()
	}
	toks, err := Tokens(ctx, src)
	if err != nil {
		return t, err
	}
	for _, k := range toks {
		var e linkTarget
		switch k.Kind {
		case TokLand:
			e.Key = landKey(k.Qualifier(), k.Num)
			e.Href, e.Title, e.OK = l.Land(k.Qualifier(), k.Num)
		case TokItem:
			e.Key = itemKey(k.Qualifier(), k.Num)
			e.Href, e.Title, e.OK = l.Item(k.Qualifier(), k.Num)
		case TokMention:
			e.Key = "m" + k.Name
			e.Href, e.OK = l.Mention(k.Name)
		default:
			continue
		}
		t.Targets = append(t.Targets, e)
	}
	slices.SortFunc(t.Targets, func(a, b linkTarget) int { return strings.Compare(a.Key, b.Key) })
	return t, nil
}

type richJob struct {
	Env      Env
	Opts     RichOptions
	Links    linkTable
	NoLinker bool
}

type readmeJob struct {
	Env  Env
	Opts HTMLOptions
}

type withJob struct {
	Env  Env
	Opts Options
}

type toggled struct {
	Text string
	OK   bool
}

// Render devuelve HTML seguro para el markdown dado. Los enlaces externos llevan rel="noopener noreferrer nofollow ugc".
func Render(ctx context.Context, src []byte) (string, error) {
	return painted(ctx, "md.render", src, env(), "", func() (string, error) { return renderHere(src) })
}

// RenderWith es Render con los enlaces e imágenes relativos reescritos hacia las rutas del proyecto: `[x](docs/a.md)` apunta al
// archivo en el mismo @N que se está leyendo y `![x](img/a.png)` a su contenido crudo. Las direcciones absolutas, los
// anclajes (`#x`) y mailto: no se tocan; las que se salen del proyecto (`../../..`) quedan sin enlace.
func RenderWith(src []byte, o Options) (string, error) {
	ctx := owner(o.Ctx)
	sent := o
	sent.Ctx = nil // el contexto no viaja
	return painted(ctx, "md.with", src, withJob{env(), sent}, "", func() (string, error) { return renderWithHere(src, o) })
}

// RenderReadme convierte un README (o unas notas de versión) en HTML seguro. Es el único camino para un documento con HTML:
// quien lo muestre no necesita saber nada más que dónde vive (para resolver sus enlaces, imágenes y vídeos relativos).
func RenderReadme(src []byte, o HTMLOptions) (string, error) {
	if o.FrontMatter {
		o.FrontMatter = false
		if table, rest, ok := splitFrontMatter(src); ok {
			out, err := RenderReadme(rest, o)
			return table + out, err
		}
	}
	ctx := owner(o.Ctx)
	sent := o
	sent.Ctx = nil // el contexto no viaja
	local := func() (string, error) { return renderReadmeHere(src, o) }
	return paint(src, o.Full, local, func() (string, error) {
		job := readmeJob{env(), sent}
		return withinWait(ctx, func(ctx context.Context) (string, error) { return remoteReadme(ctx, src, job, o) })
	})
}

// readmeWait es lo que una petición espera en total al pintor por un README, con el hueco, la pintada y el repuesto sin HTML.
// Lo que no llegó sigue pintándose y queda en la caché del pintor para cuando la página lo vuelva a pedir.
const readmeWait = 2500 * time.Millisecond

// withinWait ejecuta f y deja de esperarla a los readmeWait (o al plazo de ctx, si vence antes) con pintor.ErrBusy.
func withinWait(ctx context.Context, f func(context.Context) (string, error)) (string, error) {
	limit := readmeWait
	if d, ok := ctx.Deadline(); ok {
		limit = max(min(limit, time.Until(d)), 20*time.Millisecond) // lo ya pintado llega aunque el plazo esté gastado
	}
	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() {
		r := result{err: pintor.ErrBusy} // lo que queda si f entra en pánico
		defer func() { done <- r }()
		defer obs.Rescue("md.readme") // fuera de la petición, un pánico tumbaría el servidor
		out, err := f(context.WithoutCancel(ctx))
		r = result{out, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.out, r.err
	case <-timer.C:
		return "", pintor.ErrBusy
	}
}

// remoteReadme pide el README al pintor. Con HTML escrito a mano lo pide con él; si esa pintada no sale (el proceso murió,
// tardó o no está), lo pide sin él. Lo que se haría aquí, si no hubiera pintor, va siempre sin HTML.
func remoteReadme(ctx context.Context, src []byte, job readmeJob, o HTMLOptions) (string, error) {
	here := func() (readmePage, error) { return readmePageHere(src, o) }
	failed := false
	if bytes.IndexByte(src, '<') >= 0 {
		page, err := pintor.Do(ctx, "md.readme.html", src, job, here)
		if err == nil {
			return page.result()
		}
		failed = true
	}
	page, err := pintor.Do(ctx, "md.readme", src, job, here)
	if err != nil {
		return "", err
	}
	page.NoHTML = failed
	return page.result()
}

// RenderRichWith es RenderRich con ajustes por texto.
func RenderRichWith(src []byte, l Linker, o RichOptions) (string, error) {
	if o.Lang == "" && (o.Tasks != nil || len(o.Subs) > 0) { // solo ahí hay rótulos: el resto comparte la caché entre idiomas
		o.Lang = idioma.Actual(owner(o.Ctx))
	}
	local := func() (string, error) { return renderRichWithHere(src, l, o) }
	if !pintor.Active() {
		return local()
	}
	if tooCostly(src) {
		return plain(src, PlainNotice, ""), nil
	}
	ctx := owner(o.Ctx)
	sent := o
	sent.Ctx = nil
	links, err := tableOf(ctx, src, l)
	if err != nil { // sin saber qué enlaza no se pinta: ni enlaces de menos que se guarden, ni de más
		return plain(src, unformatted, ""), errNotShown
	}
	job := richJob{Env: env(), Opts: sent, Links: links, NoLinker: l == nil}
	here := func() (readmePage, error) { return pageOf(local()) }
	return paint(src, "", local, func() (string, error) {
		page, err := pintor.Do(ctx, "md.rich", src, job, here)
		if err != nil {
			return "", err
		}
		return page.result()
	})
}

// owner es de quién es una pintada; sin contexto, del propio servidor.
func owner(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// mayRefer dice si el texto puede llevar una referencia: sin estas marcas no hace falta preguntar al pintor.
func mayRefer(src []byte) bool {
	return bytes.ContainsAny(src, "@#") || bytes.Contains(src, []byte("://"))
}

// ---------- lo que se lee de un texto ----------
//
// Un fallo nunca se confunde con un resultado vacío: estas funciones devuelven ErrUnavailable y quien llama oculta (al leer) o
// no escribe nada (al guardar).

// ask pide al pintor algo que se lee de un texto. ctx dice de quién es (ver tope.Who); sin él, del propio servidor.
func ask[T, O any](ctx context.Context, op string, src []byte, opts O, here func() (T, error)) (T, error) {
	v, err := pintor.Do(owner(ctx), op, src, opts, here) // el hueco cuenta para quien lo pide
	var zero T
	switch {
	case err == nil:
		return v, nil
	case errors.Is(err, pintor.ErrNotPainted):
		return zero, ErrUnreadable
	}
	return zero, ErrUnavailable
}

// study es analyze para quien necesita saber si se leyó. Lo que pasa de los topes no se lee ni se pinta, y eso no es un fallo.
func study(src []byte, f func()) (read bool, err error) {
	if tooCostly(src) {
		return false, nil
	}
	if !analyze(src, f) {
		return false, ErrUnavailable
	}
	return true, nil
}

// Tokens devuelve las referencias y menciones de un markdown, sin repetir y en orden de aparición. No mira el
// código ni los enlaces, porque recorre el mismo árbol que el render.
func Tokens(ctx context.Context, src []byte) ([]Token, error) {
	if !mayRefer(src) || tooCostly(src) {
		return nil, nil
	}
	return ask(ctx, "md.tokens", src, env(), func() ([]Token, error) { return tokensHere(src) })
}

// Neutralize escapa con una barra invertida cada referencia o mención de un markdown (`#12`, `@7`, `@ana`), de modo que
// al pintarlo salgan como texto y no enlacen ni avisen a nadie. Es para texto que viene de otro sistema (los issues que
// se importan de GitHub), cuyos `#12` son de allí. No toca el código ni los enlaces: ahí nunca se enlazan.
func Neutralize(ctx context.Context, src string) (string, error) {
	if !mayRefer([]byte(src)) || tooCostly([]byte(src)) {
		return src, nil
	}
	return ask(ctx, "md.neutralize", []byte(src), env(), func() (string, error) { return neutralizeHere(src) })
}

// Qualify pone `proyecto` delante de cada `#12` y `@7` sin proyecto de un markdown (`proyecto#12`, `proyecto@7`), para que un
// texto que se lleva a otro proyecto siga apuntando a lo mismo. No toca menciones, código, enlaces ni lo escapado con barra.
func Qualify(ctx context.Context, src, project string) (string, error) {
	if !mayRefer([]byte(src)) || tooCostly([]byte(src)) {
		return src, nil
	}
	return ask(ctx, "md.qualify", []byte(src), project, func() (string, error) { return qualifyHere(src, project) })
}

// Tasks cuenta las casillas `- [ ]` y `- [x]` de un texto, sin mirar las que están dentro de bloques de código.
func Tasks(ctx context.Context, src []byte) (TaskCount, error) {
	if bytes.IndexByte(src, '[') < 0 || tooCostly(src) {
		return TaskCount{}, nil
	}
	return ask(ctx, "md.tasks", src, "", func() (TaskCount, error) { return tasksHere(src) })
}

// ToggleTask alterna la casilla número n (desde 1, en orden de aparición) y devuelve el texto nuevo. Solo cambia ese
// carácter del markdown original.
func ToggleTask(ctx context.Context, src string, n int) (string, error) {
	out, err := ask(ctx, "md.toggle", []byte(src), n, func() (toggled, error) { return toggle(src, n) })
	if err != nil {
		return src, err
	}
	if !out.OK {
		return src, ErrNoTask
	}
	return out.Text, nil
}

func toggle(src string, n int) (toggled, error) {
	out, err := toggleTaskHere(src, n)
	if errors.Is(err, ErrNoTask) {
		return toggled{}, nil
	}
	return toggled{out, err == nil}, err
}

// SuggestionBlocks devuelve las líneas propuestas de cada bloque ```suggestion, en el orden en que se pintan (el número de
// `bloque` que envía «Aplicar sugerencia»).
func SuggestionBlocks(ctx context.Context, src []byte) ([][]string, error) {
	if !bytes.Contains(src, []byte("suggestion")) || tooCostly(src) {
		return nil, nil
	}
	return ask(ctx, "md.suggestions", src, "", func() ([][]string, error) { return suggestionBlocksHere(src) })
}

func init() {
	// Temml (las fórmulas) se carga al arrancar el pintor y no en la primera página que lo necesite.
	pintor.OnStart(func() { _, _ = renderReadmeHere([]byte("$x$\n\n```go\nx := 1\n```\n"), HTMLOptions{}) })
	pintor.Register("md.render", func(src []byte, e Env) (string, error) { e.apply(); return renderHere(src) })
	pintor.Register("md.with", func(src []byte, j withJob) (string, error) { j.Env.apply(); return renderWithHere(src, j.Opts) })
	pintor.Register("md.readme", func(src []byte, j readmeJob) (readmePage, error) { j.Env.apply(); return readmePageHere(src, j.Opts) })
	// El único camino del proceso servidor hacia el HTML de una persona: los manejadores solo corren en el pintor.
	pintor.Register("md.readme.html", func(src []byte, j readmeJob) (readmePage, error) { j.Env.apply(); return readmeHTMLPage(src, j.Opts) })
	pintor.Register("md.rich", func(src []byte, j richJob) (readmePage, error) {
		j.Env.apply()
		var l Linker
		if !j.NoLinker {
			l = j.Links.linker()
		}
		return pageOf(renderRichWithHere(src, l, j.Opts))
	})
	pintor.Register("md.autolinked", func(src []byte, j autolinkJob) (string, error) {
		j.Env.apply()
		return renderAutolinkedHere(src, j.Rules)
	})
	pintor.Register("md.tokens", func(src []byte, e Env) ([]Token, error) { e.apply(); return tokensHere(src) })
	pintor.Register("md.neutralize", func(src []byte, e Env) (string, error) { e.apply(); return neutralizeHere(string(src)) })
	pintor.Register("md.qualify", func(src []byte, project string) (string, error) { return qualifyHere(string(src), project) })
	pintor.Register("md.tasks", func(src []byte, _ string) (TaskCount, error) { return tasksHere(src) })
	pintor.Register("md.tasklist", func(src []byte, _ string) ([]Task, error) { return taskListHere(src) })
	pintor.Register("md.linktask", func(src []byte, at [2]int) (toggled, error) { return linkTask(string(src), at[0], at[1]) })
	pintor.Register("md.toggle", func(src []byte, n int) (toggled, error) { return toggle(string(src), n) })
	pintor.Register("md.suggestions", func(src []byte, _ string) ([][]string, error) { return suggestionBlocksHere(src) })
}
