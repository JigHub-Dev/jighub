package tapado_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"jighub/internal/store"
)

// canales son los puntos por donde sale el motivo o la tarea de `jig land`, y lo que cada uno tiene que llamar.
var canales = []struct{ archivo, funcion, llama string }{
	{"webhooks/deliver.go", "body", "tapado.JSON"},       // webhooks y chats, también los reenvíos
	{"webhooks/service.go", "deliveryOf", "tapado.JSON"}, // el historial de entregas
	{"notify/mensaje.go", "sinEnlaces", "tapado.Texto"},  // correo
	{"notify/mail.go", "flushSecurity", "tapado.Texto"},  // correo de seguridad
	{"notify/avisos.go", "entryOfRow", "sinEnlaces"},     // correo de avisos
	{"notify/avisos.go", "entryOfNotice", "sinEnlaces"},  // correo de menciones
	{"push/reparto.go", "pending", "tapado.Texto"},       // push
	{"web/feeds_proyecto.go", "writeAtom", "taparFeed"},  // feeds Atom
	{"web/estado_seguir.go", "", "taparFeed"},            // el feed de incidentes
	{"community/feed.go", "feedWork", "tapado.Texto"},    // actividad
	{"community/stats.go", "Recent", "tapado.Texto"},     // actividad de una cuenta
	{"community/resumen_periodo.go", "PeriodSummary", "tapado.Texto"},
	{"bitacora/bitacora.go", "Read", "tapado.Texto"},                        // lo hecho por un agente
	{"releases/notas.go", "noteText", "tapado.Texto"},                       // notas de versión
	{"onboarding/espejo_saliente_tapado.go", "maskCommits", "tapado.Texto"}, // mensajes del espejo git
	{"live/decision.go", "clip", "tapado.Texto"},                            // lo que se recorta para un aviso
	{"relwatch/relwatch.go", "", "tapado.Texto"},                            // aviso de un marcador
	{"jigd/tapado.go", "Call", "c.tapar"},                                   // web, API, MCP y jh: lo leído de jig
	{"web/server.go", "New", "SetTapado"},
	{"web/server.go", "New", "tapado.Lecturas"}, // lo guardado
	{"web/server.go", "withActor", "tapado.ConFuera"},
	{"codesearch/changes.go", "ProjectChanges", "tapado.Para"},
	{"codesearch/global_autoria.go", "lastChanges", "tapado.Para"},
}

func cuerpo(t *testing.T, archivo, funcion string) string {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", archivo))
	if err != nil {
		t.Fatal(err)
	}
	if funcion == "" {
		return string(src)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, archivo, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == funcion {
			return string(src[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset])
		}
	}
	t.Fatalf("%s ya no tiene %s: di aquí por dónde sale ahora ese texto", archivo, funcion)
	return ""
}

// fuentes son los .go de internal que no son pruebas ni generados.
func fuentes(t *testing.T, visto func(rel, src string)) {
	t.Helper()
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err == nil {
			rel, _ := filepath.Rel("..", path)
			visto(filepath.ToSlash(rel), string(src))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNingunCanalSinTapado(t *testing.T) {
	for _, c := range canales {
		if !strings.Contains(cuerpo(t, c.archivo, c.funcion), c.llama) {
			t.Errorf("%s (%s) ya no llama a %s: por ahí saldría una clave", c.archivo, c.funcion, c.llama)
		}
	}
	// callanSolos leen motivos del índice y los tapa quien los enseña, o son los datos propios de quien los pide.
	callanSolos := map[string]bool{"autoria/ruta.go": true, "autoria/borrados.go": true, "accounts/mis_datos_obra.go": true,
		"projectexport/cambios.go": true}
	fuentes(t, func(rel, src string) {
		tapa := strings.Contains(src, "tapado.") || strings.Contains(src, "taparFeed(")
		switch {
		case strings.Contains(src, `"application/atom+xml; charset`) && !strings.Contains(src, "taparFeed(") && rel != "web/feeds_proyecto.go":
			t.Errorf("%s escribe un feed sin taparFeed (o sin pasar por writeAtom)", rel)
		case strings.Contains(src, ".Sender.Send(") && !strings.HasPrefix(rel, "push/"):
			t.Errorf("%s manda un push por su cuenta: pasa por push/reparto.go", rel)
		case strings.HasPrefix(rel, "webhooks/") && strings.Contains(src, ".http.Do(") && rel != "webhooks/deliver.go":
			t.Errorf("%s manda un webhook por su cuenta: pasa por body (webhooks/deliver.go)", rel)
		case !tapa && !callanSolos[rel] && !strings.HasPrefix(rel, "store/") && strings.Contains(src, "trunk_index") &&
			(strings.Contains(src, ".motive") || strings.Contains(src, " motive,")):
			t.Errorf("%s lee motivos del índice sin internal/tapado", rel)
		case !tapa && (strings.Contains(src, ".Motive") || strings.Contains(src, ".Task")) && strings.Contains(src, "http.NewRequest") &&
			!strings.HasPrefix(rel, "terminal/") && !strings.HasPrefix(rel, "mcpsrv/") && !strings.HasPrefix(rel, "jigd/"):
			t.Errorf("%s manda por http algo con motivo o tarea sin internal/tapado", rel)
		}
	})
}

// soloMiembros son las consultas con motivo que no pasan por Lecturas porque su resultado solo llega a miembros del proyecto,
// que lo leen sin tapar. Cada una dice desde dónde se llama: un llamador nuevo tiene que mirar quién lee antes de apuntarse.
var soloMiembros = map[string]struct{ llamador, porque string }{
	"QueueRevertedFixes": {"issues/cola_reintento.go",
		"la cola: queueFor exige ser miembro, la ficha del issue lo lee solo con project.land y retomar filtra por miembro"},
	"ReportChanges":  {"parte/parte.go", "el parte: One exige ser miembro y All deja solo los proyectos donde lo es; el correo se tapa al enviarlo"},
	"ReportReverts":  {"parte/parte.go", "el parte, igual que ReportChanges"},
	"ResumeConcerns": {"api/retomar.go", "retomar: projects() deja solo los proyectos donde quien llama es miembro"},
	"ResumeReverts":  {"api/retomar.go", "retomar, igual que ResumeConcerns"},
	"ResumeThreads":  {"api/retomar.go", "retomar, igual que ResumeConcerns"},
}

// tapanAlSalir son las lecturas del texto de avisos y menciones que no pasan por Lecturas: quien las llama tapa lo que manda
// (TestNingunCanalSinTapado) o no lo manda a nadie. Cada una dice desde dónde se llama.
var tapanAlSalir = map[string][]string{
	"GetOpenDigest":            {"notify/notify.go", "notify/issues_nuevas.go"}, // solo lee la cuenta del resumen abierto
	"ListPendingEmail":         {"notify/mail.go"},
	"ListPendingNoticeMail":    {"notify/avisos.go"},
	"ListPendingSecurityEmail": {"notify/mail.go"},
	"ListPushNotices":          {"push/reparto.go"},
	"ListPushConvNotices":      {"push/reparto.go"},
}

// consultasDeAvisos son las que leen la bandeja o las menciones.
func consultasDeAvisos(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../store/queries/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("sin consultas que mirar: %v", err)
	}
	table := regexp.MustCompile(`\b(FROM|JOIN|UPDATE|INTO)\s+(notifications|conv_notices)\b`)
	comment := regexp.MustCompile(`(?m)^\s*--.*$`)
	name := regexp.MustCompile(`^(\w+) :(one|many)`)
	var out []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, block := range strings.Split(string(src), "-- name: ")[1:] {
			if m := name.FindStringSubmatch(block); m != nil && table.MatchString(comment.ReplaceAllString(block, "")) {
				out = append(out, m[1])
			}
		}
	}
	return out
}

// Toda consulta de store.Querier que devuelva un motivo, un aviso o el índice del tronco pasa por Lecturas o está en soloMiembros.
func TestLecturasCubreLasConsultas(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "lecturas.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	cubiertas := map[string]bool{}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv != nil {
			cubiertas[fn.Name.Name] = true
		}
	}
	q := reflect.TypeFor[store.Querier]()
	for i := range q.NumMethod() {
		m := q.Method(i)
		if m.Type.NumOut() != 2 || strings.HasPrefix(m.Name, "Insert") || strings.HasPrefix(m.Name, "Upsert") || strings.HasPrefix(m.Name, "Update") {
			continue
		}
		fila := m.Type.Out(0)
		if fila.Kind() == reflect.Slice {
			fila = fila.Elem()
		}
		if fila.Kind() != reflect.Struct {
			continue
		}
		_, motivo := fila.FieldByName("Motive")
		sensible := motivo || fila == reflect.TypeFor[store.TrunkIndex]() || fila == reflect.TypeFor[store.Event]() || strings.Contains(m.Name, "Inbox")
		_, declarada := soloMiembros[m.Name]
		if sensible && !cubiertas[m.Name] && !declarada {
			t.Errorf("store.Querier.%s devuelve motivo o aviso y tapado.Lecturas no la tapa", m.Name)
		}
	}
	// El texto de un aviso o de una mención, se llame como se llame la consulta.
	conTexto := 0
	for _, nombre := range consultasDeAvisos(t) {
		m, hay := q.MethodByName(nombre)
		if !hay || strings.HasPrefix(nombre, "Insert") || strings.HasPrefix(nombre, "Upsert") {
			continue
		}
		fila := m.Type.Out(0)
		if fila.Kind() == reflect.Slice {
			fila = fila.Elem()
		}
		if fila.Kind() != reflect.Struct {
			continue
		}
		_, cuerpo := fila.FieldByName("Body")
		_, extracto := fila.FieldByName("Excerpt")
		if !cuerpo && !extracto {
			continue
		}
		conTexto++
		if !cubiertas[nombre] && tapanAlSalir[nombre] == nil {
			t.Errorf("store.Querier.%s devuelve el texto de un aviso y tapado.Lecturas no la tapa", nombre)
		}
	}
	if conTexto < 10 {
		t.Errorf("solo %d consultas con texto de avisos: la búsqueda ya no las encuentra", conTexto)
	}
	fuentes(t, func(rel, src string) {
		for nombre, llamadores := range tapanAlSalir {
			if !strings.HasPrefix(rel, "store/") && !slices.Contains(llamadores, rel) && !strings.HasPrefix(rel, "tapado/") && strings.Contains(src, "."+nombre+"(") {
				t.Errorf("%s llama a %s, que no tapa: cúbrela en lecturas.go o tapa al mandar", rel, nombre)
			}
		}
	})
	for nombre, d := range soloMiembros {
		if _, hay := q.MethodByName(nombre); !hay || cubiertas[nombre] || d.porque == "" {
			t.Errorf("soloMiembros[%s] sobra o no dice por qué", nombre)
		}
	}
	fuentes(t, func(rel, src string) {
		for nombre, d := range soloMiembros {
			if !strings.HasPrefix(rel, "store/") && rel != d.llamador && strings.Contains(src, "."+nombre+"(") {
				t.Errorf("%s llama a %s, que no tapa: comprueba que solo lee un miembro o cúbrela en lecturas.go", rel, nombre)
			}
		}
	})
}
