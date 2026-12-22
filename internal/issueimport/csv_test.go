package issueimport

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func csvNow() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }

func mustCSV(t *testing.T, s string) *CSVFile {
	t.Helper()
	f, err := ReadCSV("x.csv", []byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCSVArchivosHostiles(t *testing.T) {
	cases := map[string][]byte{
		"vacío":                  nil,
		"solo encabezado":        []byte("Title,Body\n"),
		"encabezado sin nombres": []byte(",,\n1,2,3\n"),
		"libro de Excel":         []byte("PK\x03\x04resto"),
		"binario":                []byte("Title\n\x00\x01\n"),
		"demasiado grande":       []byte("Title\n" + strings.Repeat("a", CSVMaxBytes)),
		"millones de columnas":   []byte("Title\n" + strings.Repeat(",", 3_000_000) + "\n"),
		"demasiadas filas":       []byte("Title\n" + strings.Repeat("a\n", CSVMaxRows+1)),
		"comilla sin cerrar":     []byte("Title,Body\nuno,\"sin cerrar\ndos,b\n"),
		"comilla suelta":         []byte("Title,Body\nuno,a \"b\" c\n"),
	}
	for name, data := range cases {
		if _, err := ReadCSV("x.csv", data); !errors.Is(err, ErrCSV) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// El tope de filas es justo ese, y las columnas dentro de comillas no cuentan.
	mustCSV(t, "Title\n"+strings.Repeat("a\n", CSVMaxRows))
	mustCSV(t, "Title\n\""+strings.Repeat(",", 1000)+"\"\n")
}

func TestCSVCodificacionesYSeparadores(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		enc  string
	}{
		"BOM":          {[]byte("\xef\xbb\xbfTítulo;Cuerpo\naño;b\n"), "UTF-8"},
		"Windows-1252": {[]byte("T\xedtulo;Cuerpo\na\xf1o;b\n"), "Windows-1252"},
		"UTF-16":       {utf16le("Título\tCuerpo\r\naño\tb\r\n"), "UTF-16"},
		"Mac antiguo":  {[]byte("Título,Cuerpo\raño,b\r"), "UTF-8"},
	} {
		f, err := ReadCSV("x.csv", c.data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		p, err := f.Preview(f.Propose(), csvNow())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if f.Encoding != c.enc || f.Header[0] != "Título" || p.Ready != 1 || p.Sample[0].Title != "año" {
			t.Errorf("%s: %s %q %+v", name, f.Encoding, f.Header, p.Sample)
		}
	}
}

// utf16le codifica con su marca (solo caracteres del plano básico).
func utf16le(s string) []byte {
	out := []byte{0xff, 0xfe}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return out
}

func TestCSVPropuestaDeColumnas(t *testing.T) {
	jira := mustCSV(t, "Summary,Issue key,Issue id,Status,Reporter,Created,Description,Fix Version/s,Labels,Labels\na,A-1,1,Done,p,,,,,\n").Propose()
	if jira.Title != 0 || jira.ID != 1 || jira.Status != 3 || jira.Author != 4 || jira.Date != 5 || jira.Body != 6 || jira.Milestone != 7 || len(jira.Labels) != 2 {
		t.Errorf("Jira: %+v", jira)
	}
	linear := mustCSV(t, "ID,Team,Title,Description,Status,Creator,Labels,Created,Project Milestone\nE-1,x,a,,Todo,p,,,\n").Propose()
	if linear.Title != 2 || linear.ID != 0 || linear.Body != 3 || linear.Author != 5 || linear.Date != 7 || linear.Milestone != 8 {
		t.Errorf("Linear: %+v", linear)
	}
	gh := mustCSV(t, "number,title,body,state,labels,milestone,createdAt,author\n1,a,,OPEN,,,,\n").Propose()
	if gh.ID != 0 || gh.Title != 1 || gh.Body != 2 || gh.Status != 3 || gh.Milestone != 5 || gh.Date != 6 || gh.Author != 7 {
		t.Errorf("GitHub: %+v", gh)
	}
}

func TestCSVFilasQueNoEntran(t *testing.T) {
	long := strings.Repeat("x", 41<<10)
	f := mustCSV(t, "id,title,body,state,labels,created\n"+
		"1,Bien,,Done,\"bug, ui\",2024-03-05\n"+ // 2
		"2,,sin título,,,\n"+ // 3
		"3,Fecha rara,,,,ayer\n"+ // 4
		"1,Bien,,Done,,2024-03-05\n"+ // 5: repetida
		"4,Largo,"+long+",,,\n"+ // 6
		"5,Futura,,,,2050-01-01\n"+ // 7
		"6,Sobran,,,,,y más\n"+ // 8
		"7,Etiqueta larga,,,"+strings.Repeat("e", 51)+",\n"+ // 9
		"8,Estado raro,,Esperando al cliente,,\n"+ // 10
		",,,,,\n"+
		"9,"+strings.Repeat("t", 300)+",,Canceled,,\n") // 12
	p, err := f.Preview(f.Propose(), csvNow())
	if err != nil {
		t.Fatal(err)
	}
	var failed []int
	for _, x := range p.Failed {
		failed = append(failed, x.Row)
	}
	want := []int{3, 4, 5, 6, 7, 8, 9}
	if len(failed) != len(want) {
		t.Fatalf("fallan %v (%+v)", failed, p.Failed)
	}
	for i := range want {
		if failed[i] != want[i] {
			t.Fatalf("fallan %v, no %v", failed, want)
		}
	}
	if p.Ready != 3 || p.Closed != 2 || f.Empty != 1 || len(p.UnknownStates) != 1 {
		t.Errorf("listas %d cerradas %d vacías %d estados %v", p.Ready, p.Closed, f.Empty, p.UnknownStates)
	}
	// El título que no cabe no se pierde: va entero en el texto.
	if last := p.Sample[len(p.Sample)-1]; len(last.Title) != 200 || !strings.HasPrefix(last.Body, "Título completo: ") {
		t.Errorf("título largo: %+v", last)
	}
	if _, err := f.Preview(CSVMapping{Title: -1, Body: -1, Status: -1, Milestone: -1, Date: -1, Author: -1, ID: -1}, csvNow()); !errors.Is(err, ErrCSV) {
		t.Errorf("sin título: %v", err)
	}
}

func TestCSVOrdenDeDiaYMes(t *testing.T) {
	for in, want := range map[string]string{
		"title,date\na,03/04/2024\n":                              "2024-04-03",
		"title,date\na,03/04/2024\nb,12/31/2023\n":                "2024-03-04",
		"title,date\na,03/04/2024\nb,31/12/2023\n":                "2024-04-03",
		"title,date\na,05/Mar/24 3:04 PM\n":                       "2024-03-05",
		"title,date\na,Tue Aug 08 2023 13:24:11 GMT+0000 (GMT)\n": "2023-08-08",
	} {
		f := mustCSV(t, in)
		p, err := f.Preview(f.Propose(), csvNow())
		if err != nil || len(p.Sample) == 0 || p.Sample[0].Date != want {
			t.Errorf("%q: %v %+v %+v", in, err, p.Sample, p.Failed)
		}
	}
}

// Lo que se guarda: el autor es quien importa, el del origen va como texto, y nada menciona ni cierra.
func TestCSVTextoQueSeGuarda(t *testing.T) {
	f := mustCSV(t, "id,title,body,state,author,created\nABC-1,T,\"fixes #1, avisa a @ana\",Done,\"@root ](http://x) `y`\",2024-01-02\n")
	src, err := f.Source(f.Propose(), csvNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []Issue
	if err := src.Issues(context.Background(), true, func(i Issue) error { got = append(got, i); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	in, err := csvInput(context.Background(), "x.csv", got[0], "bea")
	if err != nil {
		t.Fatal(err)
	}
	if in.Author != "bea" || in.By != "bea" || in.ClosedBy != "bea" || in.Open || len(in.Assignees) != 0 || len(in.Comments) != 0 {
		t.Errorf("%+v", in)
	}
	for _, want := range []string{`\#1`, `\@ana`, "Autor en el origen: `@root ](http://x) 'y'`", "Identificador en el origen: `ABC-1`"} {
		if !strings.Contains(in.Body, want) {
			t.Errorf("falta %q en %q", want, in.Body)
		}
	}
}

func TestCSVArchivosALaEspera(t *testing.T) {
	m := NewManager(nil)
	f := mustCSV(t, "title\na\n")
	project, ana, bea := uuid.New(), uuid.New(), uuid.New()
	id := m.KeepCSV(f, project, ana)
	if _, ok := m.CSVUpload(id, project, ana); !ok {
		t.Fatal("no está")
	}
	if _, ok := m.CSVUpload(id, project, bea); ok {
		t.Error("lo ve otra persona")
	}
	if _, ok := m.CSVUpload(id, uuid.New(), ana); ok {
		t.Error("se ve desde otro proyecto")
	}
	next := m.KeepCSV(f, project, ana)
	if _, ok := m.CSVUpload(id, project, ana); ok {
		t.Error("cada persona tiene uno")
	}
	now := time.Now()
	m.Now = func() time.Time { return now.Add(2 * time.Hour) }
	if _, ok := m.CSVUpload(next, project, ana); ok {
		t.Error("no caducó")
	}
}

func TestCSVAsignadosYComentariosQueNoEntran(t *testing.T) {
	for in, want := range map[string]string{"ana,bea": "ana|bea", "Pérez, Juan": "Pérez, Juan", "ana; @bea | c": "ana|@bea|c", " ": ""} {
		if got := strings.Join(splitPeople(in), "|"); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	long := strings.Repeat("x", 41<<10)
	f := mustCSV(t, "title,comment,comment,closed at\n"+
		"a,"+long+",bien,\n"+ // 2: entra sin el primer comentario
		"b,,,ayer\n") // 3: fecha de cierre que no se entiende
	p, err := f.Preview(f.Propose(), csvNow())
	if err != nil {
		t.Fatal(err)
	}
	if p.Ready != 1 || p.Comments != 1 || p.NotesTotal != 1 || len(p.Notes) != 1 || !strings.HasPrefix(p.Notes[0].Reason, "comentario 1: ") {
		t.Errorf("%+v", p)
	}
	if len(p.Failed) != 1 || p.Failed[0].Row != 3 {
		t.Errorf("fallan %+v", p.Failed)
	}
}
