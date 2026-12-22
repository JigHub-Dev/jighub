package web_test

import (
	"fmt"
	"regexp"
	"strings"
)

// Un lector de HTML mínimo para las pruebas de accesibilidad: lo bastante bueno para la salida de templ (bien formada),
// sin añadir dependencias. No es un navegador: no aplica CSS ni corrige HTML roto.

type hnode struct {
	tag    string // "#text" para texto; "" para la raíz
	attr   map[string]string
	text   string
	kids   []*hnode
	parent *hnode
}

var voidTags = map[string]bool{"meta": true, "link": true, "input": true, "img": true, "br": true, "hr": true, "source": true,
	"area": true, "base": true, "col": true, "embed": true, "track": true, "wbr": true}

var rawTags = map[string]bool{"script": true, "style": true, "textarea": true, "title": true}

var attrRe = regexp.MustCompile(`([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+)))?`)

func parseHTML(src string) *hnode {
	root := &hnode{}
	cur := root
	i := 0
	for i < len(src) {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			addText(cur, src[i:])
			break
		}
		if lt > 0 {
			addText(cur, src[i:i+lt])
			i += lt
		}
		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			end := strings.Index(src[i:], "-->")
			if end < 0 {
				return root
			}
			i += end + 3
			continue
		case strings.HasPrefix(src[i:], "<!"):
			end := strings.IndexByte(src[i:], '>')
			if end < 0 {
				return root
			}
			i += end + 1
			continue
		}
		// Etiqueta: busca el '>' que cierra respetando comillas.
		j, q := i+1, byte(0)
		for ; j < len(src); j++ {
			c := src[j]
			if q != 0 {
				if c == q {
					q = 0
				}
			} else if c == '"' || c == '\'' {
				q = c
			} else if c == '>' {
				break
			}
		}
		if j >= len(src) {
			return root
		}
		raw := src[i+1 : j]
		i = j + 1
		if strings.HasPrefix(raw, "/") {
			name := strings.ToLower(strings.TrimSpace(raw[1:]))
			for n := cur; n != nil && n != root; n = n.parent {
				if n.tag == name {
					cur = n.parent
					break
				}
			}
			continue
		}
		selfClose := strings.HasSuffix(raw, "/")
		raw = strings.TrimSuffix(raw, "/")
		k := 0
		for k < len(raw) && !strings.ContainsRune(" \t\r\n", rune(raw[k])) {
			k++
		}
		name := strings.ToLower(raw[:k])
		n := &hnode{tag: name, attr: map[string]string{}, parent: cur}
		for _, m := range attrRe.FindAllStringSubmatch(raw[k:], -1) {
			v := m[2] + m[3] + m[4]
			n.attr[strings.ToLower(m[1])] = unescape(v)
		}
		cur.kids = append(cur.kids, n)
		if voidTags[name] || selfClose {
			continue
		}
		if rawTags[name] {
			end := strings.Index(strings.ToLower(src[i:]), "</"+name)
			if end < 0 {
				return root
			}
			if name != "script" && name != "style" {
				addText(n, src[i:i+end])
			}
			i += end
			if c := strings.IndexByte(src[i:], '>'); c >= 0 {
				i += c + 1
			}
			continue
		}
		cur = n
	}
	return root
}

func addText(n *hnode, s string) {
	if s == "" {
		return
	}
	n.kids = append(n.kids, &hnode{tag: "#text", text: unescape(s), parent: n})
}

var unescaper = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&#34;", `"`, "&quot;", `"`, "&#39;", "'", "&apos;", "'", "&nbsp;", "\u00a0")

func unescape(s string) string { return unescaper.Replace(s) }

func (n *hnode) walk(f func(*hnode)) {
	f(n)
	for _, k := range n.kids {
		k.walk(f)
	}
}

func (n *hnode) all(tag string) []*hnode {
	var out []*hnode
	n.walk(func(x *hnode) {
		if x.tag == tag {
			out = append(out, x)
		}
	})
	return out
}

func (n *hnode) has(attr string) bool { _, ok := n.attr[attr]; return ok }

func (n *hnode) ancestor(tag string) *hnode {
	for p := n.parent; p != nil; p = p.parent {
		if p.tag == tag {
			return p
		}
	}
	return nil
}

// hidden dice si el nodo o un ancestro está fuera del árbol de accesibilidad (hidden, aria-hidden, inert, type=hidden).
func (n *hnode) hidden() bool {
	for p := n; p != nil; p = p.parent {
		if p.tag == "#text" || p.tag == "" {
			continue
		}
		if p.has("hidden") || p.attr["aria-hidden"] == "true" || p.has("inert") || (p.tag == "input" && p.attr["type"] == "hidden") {
			return true
		}
	}
	return false
}

func (n *hnode) textContent() string {
	var b strings.Builder
	var rec func(*hnode)
	rec = func(x *hnode) {
		if x.tag == "#text" {
			b.WriteString(x.text)
			return
		}
		if x.has("hidden") || x.attr["aria-hidden"] == "true" || x.tag == "script" || x.tag == "style" {
			return
		}
		if x.tag == "img" {
			b.WriteString(" " + x.attr["alt"] + " ")
		}
		if x.tag == "svg" {
			for _, t := range x.all("title") {
				b.WriteString(" " + t.textContent() + " ")
			}
		}
		for _, k := range x.kids {
			rec(k)
		}
	}
	for _, k := range n.kids {
		rec(k)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// byID indexa los ids del documento y devuelve además los repetidos.
func byID(root *hnode) (map[string]*hnode, []string) {
	m := map[string]*hnode{}
	var dup []string
	root.walk(func(n *hnode) {
		if id := n.attr["id"]; id != "" {
			if _, ok := m[id]; ok {
				dup = append(dup, id)
			}
			m[id] = n
		}
	})
	return m, dup
}

// accName calcula (de forma simplificada) el nombre accesible de un control.
func accName(n *hnode, ids map[string]*hnode, root *hnode) string {
	if l := n.attr["aria-labelledby"]; l != "" {
		var parts []string
		for _, id := range strings.Fields(l) {
			if t, ok := ids[id]; ok {
				parts = append(parts, t.textContent())
			}
		}
		if s := strings.TrimSpace(strings.Join(parts, " ")); s != "" {
			return s
		}
	}
	if s := strings.TrimSpace(n.attr["aria-label"]); s != "" {
		return s
	}
	if n.tag == "input" || n.tag == "select" || n.tag == "textarea" {
		if id := n.attr["id"]; id != "" {
			for _, lb := range root.all("label") {
				if lb.attr["for"] == id {
					if s := lb.textContent(); s != "" {
						return s
					}
				}
			}
		}
		if lb := n.ancestor("label"); lb != nil {
			if s := lb.textContent(); s != "" {
				return s
			}
		}
		if n.tag == "input" && (n.attr["type"] == "submit" || n.attr["type"] == "button" || n.attr["type"] == "reset") {
			if s := strings.TrimSpace(n.attr["value"]); s != "" {
				return s
			}
		}
		return strings.TrimSpace(n.attr["title"])
	}
	if n.tag == "img" {
		return strings.TrimSpace(n.attr["alt"])
	}
	if s := n.textContent(); s != "" {
		return s
	}
	return strings.TrimSpace(n.attr["title"])
}

// checkA11y revisa los invariantes de una página completa y devuelve los fallos, uno por línea legible.
func checkA11y(doc string) []string {
	root := parseHTML(doc)
	ids, dup := byID(root)
	var bad []string
	fail := func(f string, a ...any) { bad = append(bad, fmt.Sprintf(f, a...)) }

	htmls := root.all("html")
	if len(htmls) != 1 || htmls[0].attr["lang"] == "" {
		fail("falta <html lang>")
	}
	var titulos []*hnode
	for _, h := range root.all("head") {
		titulos = append(titulos, h.all("title")...)
	}
	if len(titulos) != 1 || strings.TrimSpace(titulos[0].textContent()) == "" {
		fail("falta <title> con texto en <head>")
	}
	viewportOK := false
	for _, x := range root.all("meta") {
		if x.attr["name"] == "viewport" && !strings.Contains(x.attr["content"], "user-scalable=no") && !strings.Contains(x.attr["content"], "maximum-scale") {
			viewportOK = true
		}
	}
	if !viewportOK {
		fail("falta meta viewport, o bloquea el zoom")
	}
	for _, d := range dup {
		fail("id repetido %q", d)
	}

	// Estructura: un h1, un main, enlace de salto que apunta a un id existente, landmarks con nombre.
	var h1s int
	prev := 0
	for _, h := range hnodesInOrder(root, "h1", "h2", "h3", "h4", "h5", "h6") {
		if h.hidden() {
			continue
		}
		lvl := int(h.tag[1] - '0')
		if lvl == 1 {
			h1s++
		}
		if h.textContent() == "" {
			fail("encabezado <%s> vacío", h.tag)
		}
		if prev != 0 && lvl > prev+1 {
			fail("salto de encabezados h%d a h%d (%q)", prev, lvl, h.textContent())
		}
		prev = lvl
	}
	if h1s != 1 {
		fail("debe haber un solo h1 y hay %d", h1s)
	}
	if n := len(root.all("main")); n != 1 {
		fail("debe haber un <main> y hay %d", n)
	}
	skip := false
	for _, a := range root.all("a") {
		if strings.HasPrefix(a.attr["href"], "#") && strings.Contains(a.attr["class"], "salto") {
			skip = true
			if _, ok := ids[strings.TrimPrefix(a.attr["href"], "#")]; !ok {
				fail("el enlace de salto apunta a un id que no existe")
			}
		}
	}
	if !skip {
		fail("falta el enlace «Saltar al contenido»")
	}
	navs := root.all("nav")
	seen := map[string]bool{}
	for _, nv := range navs {
		l := accName(&hnode{attr: map[string]string{"aria-label": nv.attr["aria-label"], "aria-labelledby": nv.attr["aria-labelledby"]}}, ids, root)
		if len(navs) > 1 && l == "" {
			fail("hay varios <nav> y uno no tiene nombre")
		}
		if l != "" && seen[l] {
			fail("dos <nav> con el mismo nombre %q", l)
		}
		seen[l] = true
	}

	// Referencias ARIA y de formulario.
	root.walk(func(n *hnode) {
		for _, a := range []string{"aria-labelledby", "aria-describedby", "aria-controls"} {
			for _, id := range strings.Fields(n.attr[a]) {
				if _, ok := ids[id]; !ok && !n.hidden() {
					fail("<%s> %s=%q apunta a un id inexistente", n.tag, a, id)
				}
			}
		}
		if n.tag == "label" && n.attr["for"] != "" {
			if _, ok := ids[n.attr["for"]]; !ok {
				fail("<label for=%q> sin control", n.attr["for"])
			}
		}
	})

	// Nombres accesibles.
	for _, n := range root.all("input") {
		if n.hidden() {
			continue
		}
		if accName(n, ids, root) == "" {
			fail("<input name=%q type=%q> sin etiqueta", n.attr["name"], n.attr["type"])
		}
	}
	for _, tag := range []string{"select", "textarea"} {
		for _, n := range root.all(tag) {
			if !n.hidden() && accName(n, ids, root) == "" {
				fail("<%s name=%q> sin etiqueta", tag, n.attr["name"])
			}
		}
	}
	for _, n := range root.all("button") {
		if !n.hidden() && accName(n, ids, root) == "" {
			fail("<button> sin nombre (class=%q)", n.attr["class"])
		}
	}
	for _, n := range root.all("a") {
		if n.hidden() || !n.has("href") {
			continue
		}
		if accName(n, ids, root) == "" {
			fail("<a href=%q> sin nombre", n.attr["href"])
		}
		if n.attr["target"] == "_blank" && !strings.Contains(n.attr["rel"], "noopener") {
			fail("<a href=%q target=_blank> sin rel=noopener", n.attr["href"])
		}
	}
	for _, n := range root.all("img") {
		if !n.has("alt") && n.attr["role"] != "presentation" {
			fail("<img src=%q> sin alt", n.attr["src"])
		}
	}
	for _, n := range root.all("svg") {
		if n.attr["role"] == "img" && accName(n, ids, root) == "" {
			fail("<svg role=img> sin nombre")
		}
	}
	for _, n := range root.all("dialog") {
		if accName(&hnode{attr: map[string]string{"aria-label": n.attr["aria-label"], "aria-labelledby": n.attr["aria-labelledby"]}}, ids, root) == "" {
			fail("<dialog id=%q> sin nombre", n.attr["id"])
		}
	}
	for _, n := range root.all("iframe") {
		if n.attr["title"] == "" {
			fail("<iframe> sin title")
		}
	}

	// Tablas: con th y scope.
	for _, t := range root.all("table") {
		if t.attr["role"] == "presentation" || t.attr["role"] == "none" {
			continue
		}
		ths := t.all("th")
		if len(ths) == 0 {
			fail("<table> sin <th>")
		}
		for _, th := range ths {
			if th.attr["scope"] == "" && len(t.all("th")) > 0 && th.parent != nil && !(th.parent.tag == "tr" && isHeadRow(th)) {
				fail("<th> %q sin scope", th.textContent())
			}
		}
	}

	// aria-current vacío equivale a «false»: el elegido no se anuncia.
	root.walk(func(n *hnode) {
		if v, ok := n.attr["aria-current"]; ok && v == "" {
			fail("<%s> con aria-current sin valor", n.tag)
		}
	})

	// Zona viva para avisos.
	hasLive := false
	root.walk(func(n *hnode) {
		if n.attr["aria-live"] != "" || n.attr["role"] == "status" || n.attr["role"] == "alert" {
			hasLive = true
		}
	})
	if !hasLive {
		fail("no hay ninguna región aria-live / role=status")
	}
	return bad
}

func isHeadRow(th *hnode) bool {
	return th.parent.parent != nil && th.parent.parent.tag == "thead"
}

func hnodesInOrder(root *hnode, tags ...string) []*hnode {
	set := map[string]bool{}
	for _, t := range tags {
		set[t] = true
	}
	var out []*hnode
	root.walk(func(n *hnode) {
		if set[n.tag] {
			out = append(out, n)
		}
	})
	return out
}
