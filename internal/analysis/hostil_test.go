package analysis

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// Los argumentos de un mensaje se ponen de una pasada: uno que nombra los huecos de los siguientes no multiplica el texto.
func TestSARIFArgumentosNoSeExpanden(t *testing.T) {
	args := make([]string, 0, 10)
	for i := 1; i <= 10; i++ {
		args = append(args, `"`+strings.Repeat("{"+strconv.Itoa(i)+"}", 60)+`"`)
	}
	doc := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x","rules":[{"id":"r","messageStrings":{"m":{"text":"` +
		strings.Repeat("{0}", 300) + `"}}}]}},"results":[{"ruleId":"r","message":{"id":"m","arguments":[` + strings.Join(args, ",") + `]}}]}]}`
	tools, err := ParseSARIF(strings.NewReader(doc), "")
	if err != nil {
		t.Fatal(err)
	}
	got := tools[0].Results[0].Message
	if !strings.HasPrefix(got, "{1}{1}") || utf8.RuneCountInString(got) > MaxMessage {
		t.Fatalf("mensaje de %d runas que empieza por %.20q", utf8.RuneCountInString(got), got)
	}
}

// La regla se encuentra por su identificador esté en el driver o en una extensión, y manda la primera.
func TestSARIFReglaPorIdentificador(t *testing.T) {
	doc := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x","rules":[{"id":"a","name":"del driver"}]},
		"extensions":[{"rules":[{"id":"a","name":"de la extensión"},{"id":"b","name":"solo ahí"}]}]},
		"results":[{"ruleId":"a"},{"ruleId":"b"},{"ruleId":"c"}]}]}`
	tools, err := ParseSARIF(strings.NewReader(doc), "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range tools[0].Results {
		names = append(names, r.RuleName)
	}
	if got := strings.Join(names, "|"); got != "del driver|solo ahí|" {
		t.Fatalf("reglas %q", got)
	}
}

func FuzzSARIF(f *testing.F) {
	f.Add(`{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x"}},"results":[]}]}`)
	f.Add(`{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x","rules":[{"id":"r","messageStrings":{"m":{"text":"{0}"}}}]},"extensions":[{}]},"artifacts":[{"location":{"uri":"a%20b"}}],"results":[{"ruleIndex":0,"rule":{"toolComponent":{"index":0}},"message":{"id":"m","arguments":["{1}"]},"locations":[{"physicalLocation":{"artifactLocation":{"index":0},"region":{"startLine":-1,"endLine":9999999999}}}]}]}]}`)
	f.Add(`{"runs":[[[[[[[`)
	f.Fuzz(func(t *testing.T, doc string) {
		tools, err := ParseSARIF(strings.NewReader(doc), "p/")
		if err != nil {
			return
		}
		for _, tool := range tools {
			for _, r := range tool.Results {
				if utf8.RuneCountInString(r.Message) > MaxMessage || len(r.Path) > MaxPath || r.Line < 0 || r.EndLine < r.Line {
					t.Fatalf("resultado fuera de tope: %+v", r)
				}
			}
		}
	})
}

func FuzzCoverage(f *testing.F) {
	f.Add("mode: set\nm/a.go:1.2,3.4 5 1\n")
	f.Add("SF:a.py\nDA:1,1\nDA:-1,x\nDA:9999999999999,1\nend_of_record\n")
	f.Add("mode: set\n:.,. 1 1\na:9.9,1.1 1 NaN\n")
	f.Fuzz(func(t *testing.T, doc string) {
		for _, format := range []string{FormatGo, FormatLCOV} {
			c, err := ParseCoverage(strings.NewReader(doc), format, "m/")
			if err != nil {
				continue
			}
			for _, file := range c.Files {
				if file.Covered < 0 || file.Covered > file.Total || file.Total > MaxLine {
					t.Fatalf("cuentas imposibles: %d de %d", file.Covered, file.Total)
				}
			}
		}
	})
}

func FuzzCoverageXML(f *testing.F) {
	f.Add(`<coverage><sources><source>/w</source></sources><packages><package><classes><class filename="a.py"><lines><line number="1" hits="1"/></lines></class></classes></package></packages></coverage>`)
	f.Add(`<report><group name="g"><package name="p"><sourcefile name="A.java"><line nr="1" ci="1"/></sourcefile></package></group></report>`)
	f.Add(`<coverage><project><file path="/w/a.php"><line num="1" type="stmt" count="1"/></file></project></coverage>`)
	f.Add(`<coverage><class filename=".."><line/></coverage></report>`)
	f.Fuzz(func(t *testing.T, doc string) {
		for _, format := range []string{FormatCobertura, FormatJaCoCo, FormatClover} {
			x, err := ParseXML(strings.NewReader(doc), format)
			if err != nil {
				continue
			}
			_, _ = x.Match([]string{"a.py", "src/p/A.java", "a.php"}, "/w", "src")
		}
	})
}
