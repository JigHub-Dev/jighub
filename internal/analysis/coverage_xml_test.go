package analysis

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func coberturaDoc(source string, files ...string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" ?><!DOCTYPE coverage SYSTEM "http://cobertura.sourceforge.net/xml/coverage-04.dtd">`)
	b.WriteString(`<coverage>`)
	if source != "" {
		b.WriteString(`<sources><source>` + source + `</source></sources>`)
	}
	b.WriteString(`<packages><package name="p"><classes>`)
	for _, f := range files {
		// Las líneas de <methods> repiten las de la clase y no se leen.
		b.WriteString(`<class name="c" filename="` + f + `"><methods><method><lines><line number="9" hits="1"/></lines></method></methods>` +
			`<lines><line number="1" hits="3"/><line number="2" hits="0"/></lines></class>`)
	}
	b.WriteString(`</classes></package></packages></coverage>`)
	return b.String()
}

func matchXML(t *testing.T, format, doc, strip, folder string, tree ...string) (Coverage, []string, error) {
	t.Helper()
	x, err := ParseXML(strings.NewReader(doc), format)
	if err != nil {
		return Coverage{}, nil, err
	}
	c, err := x.Match(tree, strip, folder)
	var paths []string
	for _, f := range c.Files {
		paths = append(paths, f.Path)
	}
	return c, paths, err
}

func TestCoberturaXML(t *testing.T) {
	tree := []string{"src/app/a.py", "src/app/b.py", "app/a.py", "setup.py", "otro/util.py"}
	for name, c := range map[string]struct {
		source, strip, folder string
		files, want           []string
		unmatched             int
	}{
		// El <source> del runner dice que es src/: gana aunque en la raíz haya otro app/a.py.
		"runner":        {source: "/home/ci/w/repo/src", files: []string{"app/a.py", "app/b.py"}, want: []string{"src/app/a.py", "src/app/b.py"}},
		"raíz":          {source: "/home/ci/w/repo", files: []string{"setup.py", "no/esta.py"}, want: []string{"setup.py"}, unmatched: 1},
		"windows":       {source: `C:\a\repo\src`, files: []string{`app\b.py`}, want: []string{"src/app/b.py"}},
		"disco":         {source: "/", files: []string{"home/ci/repo/src/app/b.py"}, want: []string{"src/app/b.py"}},
		"absoluto":      {files: []string{"/w/repo/src/app/b.py", "/usr/lib/x/setup.py"}, want: []string{"src/app/b.py"}, unmatched: 1},
		"sin source":    {files: []string{"./src/app/b.py"}, want: []string{"src/app/b.py"}},
		"strip":         {source: "/w/repo", strip: "/w/repo", files: []string{"src/app/a.py"}, want: []string{"src/app/a.py"}},
		"carpeta":       {folder: "otro", files: []string{"util.py"}, want: []string{"otro/util.py"}},
		"no sale":       {source: "/w", files: []string{"../../etc/passwd", "setup.py"}, want: []string{"setup.py"}, unmatched: 1},
		"nombre suelto": {source: "/w/repo", files: []string{"a.py", "setup.py"}, want: []string{"setup.py"}, unmatched: 1},
	} {
		list := tree
		if c.folder != "" {
			list = []string{"otro/util.py"}
		}
		cov, paths, err := matchXML(t, FormatCobertura, coberturaDoc(c.source, c.files...), c.strip, c.folder, list...)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !slices.Equal(paths, c.want) || cov.Unmatched != c.unmatched {
			t.Errorf("%s: %v (%d sin casar), se esperaba %v (%d)", name, paths, cov.Unmatched, c.want, c.unmatched)
		}
		if f := cov.Files[0]; !slices.Equal(f.Hit, []int32{1, 1}) || !slices.Equal(f.Miss, []int32{2, 2}) {
			t.Errorf("%s: líneas %+v", name, f)
		}
	}

	// Dos <source> con el mismo nombre de archivo: no se elige.
	two := strings.Replace(coberturaDoc("/w/uno", "x.py", "solo.py"), "</source>", "</source><source>/w/dos</source>", 1)
	cov, paths, err := matchXML(t, FormatCobertura, two, "", "", "uno/x.py", "uno/solo.py", "dos/x.py")
	if err != nil || !slices.Equal(paths, []string{"uno/solo.py"}) || cov.Unmatched != 1 || !slices.Equal(cov.UnmatchedFiles, []string{"x.py"}) {
		t.Errorf("ambiguo: %v %+v %v", paths, cov, err)
	}

	var fe *FormatError
	if _, _, err := matchXML(t, FormatCobertura, coberturaDoc("", "no/esta.py"), "", "", tree...); !errors.As(err, &fe) || !strings.Contains(fe.Msg, "ninguno de los 1") || !strings.Contains(fe.Msg, "«no/esta.py»") {
		t.Errorf("sin ninguno: %v", err)
	}
}

func TestJaCoCoXML(t *testing.T) {
	const doc = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><!DOCTYPE report PUBLIC "-//JACOCO//DTD Report 1.1//EN" "report.dtd">
<report name="r"><group name="g"><package name="com/ej"><class name="com/ej/A" sourcefilename="A.java"><method name="m" line="3"/></class>
<sourcefile name="A.java"><line nr="3" mi="0" ci="2"/><line nr="4" mi="5" ci="0"/><line nr="5" mi="0" ci="0"/></sourcefile>
<sourcefile name="Doble.java"><line nr="1" mi="0" ci="1"/></sourcefile>
<sourcefile name="Falta.java"><line nr="1" mi="0" ci="1"/></sourcefile></package></group></report>`
	tree := []string{"a/src/main/java/com/ej/A.java", "a/src/main/java/com/ej/Doble.java", "b/src/main/java/com/ej/Doble.java",
		"xcom/ej/Falta.java"}
	cov, paths, err := matchXML(t, FormatJaCoCo, doc, "", "", tree...)
	if err != nil || !slices.Equal(paths, []string{"a/src/main/java/com/ej/A.java"}) || cov.Unmatched != 2 {
		t.Fatalf("%v %+v %v", paths, cov, err)
	}
	if !slices.Equal(cov.UnmatchedFiles, []string{"com/ej/Doble.java", "com/ej/Falta.java"}) {
		t.Errorf("sin casar: %v", cov.UnmatchedFiles)
	}
	if f := cov.Files[0]; !slices.Equal(f.Hit, []int32{3, 3}) || !slices.Equal(f.Miss, []int32{4, 4}) {
		t.Errorf("líneas %+v", f)
	}
	// strip_prefix quita el paquete raíz que no tiene carpeta.
	if _, paths, err = matchXML(t, FormatJaCoCo, doc, "com", "", "k/ej/A.java"); err != nil || !slices.Equal(paths, []string{"k/ej/A.java"}) {
		t.Errorf("strip: %v %v", paths, err)
	}
}

func TestXMLHostil(t *testing.T) {
	const tail = `<packages><package><classes><class filename="a.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`
	var fe *FormatError
	for name, doc := range map[string]string{
		"xxe":            `<!DOCTYPE coverage [<!ENTITY x SYSTEM "file:///etc/passwd">]><coverage><sources><source>&x;</source></sources>` + tail,
		"bomba":          `<!DOCTYPE coverage [<!ENTITY a "aaaa"><!ENTITY b "&a;&a;&a;&a;">]><coverage>&b;` + tail,
		"entidad":        `<coverage>&nbsp;` + tail,
		"dtd en medio":   `<coverage><!DOCTYPE x>` + tail,
		"otra raíz":      `<report>` + strings.TrimSuffix(tail, "</coverage>") + `</report>`,
		"dos raíces":     `<coverage/><coverage>` + tail,
		"cortado":        `<coverage><packages>`,
		"vacío":          `<coverage/>`,
		"no es xml":      `hola`,
		"otro juego":     `<?xml version="1.0" encoding="utf-7"?><coverage>` + tail,
		"cierre cruzado": `<coverage><a></b></coverage>`,
	} {
		if _, err := ParseXML(strings.NewReader(doc), FormatCobertura); !errors.As(err, &fe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, doc := range map[string]string{
		"anidado":   `<coverage>` + strings.Repeat("<a>", maxXMLDepth+1),
		"etiqueta":  `<coverage ` + strings.Repeat(`x="1" `, maxXMLToken/4) + `/>`,
		"texto":     `<coverage>` + strings.Repeat("a", maxXMLToken+2) + `</coverage>`,
		"documento": `<coverage>` + strings.Repeat("<a/>", MaxRaw/4+1),
		"líneas":    `<coverage>` + strings.Repeat("<line/>", maxLineTags+1),
	} {
		if _, err := ParseXML(strings.NewReader(doc), FormatCobertura); !errors.Is(err, ErrTooBig) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Pasado el tope de archivos, el resto se cuenta.
	var files []string
	for i := range MaxFiles + 2 {
		files = append(files, "f"+strconv.Itoa(i))
	}
	cov, _, err := matchXML(t, FormatCobertura, coberturaDoc("", files...), "", "", "f0")
	if err != nil || cov.Omitted != 2 || cov.Unmatched != MaxFiles-1 {
		t.Errorf("tope de archivos: %v omitidos %d sin casar %d", err, cov.Omitted, cov.Unmatched)
	}
}

func TestArbol(t *testing.T) {
	got, err := TreeFiles("", func(dir string) ([]Node, error) {
		if dir == "" {
			return []Node{{Path: "d", Dir: true}, {Path: "a", File: true}, {Path: "enlace"}, {Path: "../x", File: true}}, nil
		}
		return []Node{{Path: "d/b", File: true}}, nil
	})
	if err != nil || !slices.Equal(got, []string{"a", "d/b"}) {
		t.Fatalf("%v %v", got, err)
	}
	// Un árbol sin fin se corta.
	if _, err := TreeFiles("", func(dir string) ([]Node, error) { return []Node{{Path: dir + "d/", Dir: true}}, nil }); !errors.Is(err, ErrTreeTooBig) {
		t.Errorf("sin fin: %v", err)
	}
	for _, bad := range []string{"..", "a/../b", "c:/x", `a\b`} {
		if _, ok := Folder(bad); ok {
			t.Errorf("carpeta %q aceptada", bad)
		}
	}
}

func TestCloverXML(t *testing.T) {
	const doc = `<?xml version="1.0" encoding="UTF-8"?><coverage generated="1" clover="3.2.0"><project timestamp="1">
<file name="solo.js" path="/w/repo/src/solo.js"><line num="1" type="stmt" count="2"/><line num="2" type="stmt" count="0"/>
<line num="3" type="method" count="1"/><line num="4" type="cond" count="0" truecount="1" falsecount="0"/></file>
<package name="P"><file name="/w/repo/src/P.php"><class name="P"><metrics/></class><line num="7" type="stmt" count="0"/></file></package>
</project><testproject><package name="t"><file name="/w/repo/src/P.php"><line num="9" type="stmt" count="1"/></file></package></testproject></coverage>`
	cov, paths, err := matchXML(t, FormatClover, doc, "", "", "src/P.php", "src/solo.js")
	if err != nil || !slices.Equal(paths, []string{"src/P.php", "src/solo.js"}) {
		t.Fatalf("%v %+v %v", paths, cov, err)
	}
	if f := cov.Files[0]; !slices.Equal(f.Miss, []int32{7, 7}) || len(f.Hit) != 0 {
		t.Errorf("P.php: las de <testproject> no cuentan: %+v", f)
	}
	if f := cov.Files[1]; !slices.Equal(f.Hit, []int32{1, 1, 4, 4}) || !slices.Equal(f.Miss, []int32{2, 2}) {
		t.Errorf("solo.js: %+v", f)
	}
}

func TestJaCoCoAgregadoPorModulo(t *testing.T) {
	file := `<package name="com/ej"><sourcefile name="A.java"><line nr="1" mi="0" ci="1"/></sourcefile></package>`
	doc := `<report name="r"><group name="uno">` + file + `</group><group name="dos">` + strings.Replace(file, `nr="1"`, `nr="2"`, 1) +
		`</group><group name="otro">` + file + `</group></report>`
	tree := []string{"dos/src/main/java/com/ej/A.java", "uno/src/main/java/com/ej/A.java"}
	cov, paths, err := matchXML(t, FormatJaCoCo, doc, "", "", tree...)
	if err != nil || !slices.Equal(paths, []string{tree[0], tree[1]}) || cov.Unmatched != 1 {
		t.Fatalf("%v %+v %v", paths, cov, err)
	}
	if !slices.Equal(cov.Files[0].Hit, []int32{2, 2}) || !slices.Equal(cov.Files[1].Hit, []int32{1, 1}) {
		t.Errorf("cada módulo a su archivo: %+v", cov.Files)
	}
	if !slices.Equal(cov.UnmatchedFiles, []string{"com/ej/A.java"}) { // el nombre, sin el módulo
		t.Errorf("sin casar: %v", cov.UnmatchedFiles)
	}
}
