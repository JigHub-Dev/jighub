package conv_test

// D111: eliminar para siempre el texto de otra persona pasa por conv.SecondPerson, por la vía que sea. Esta prueba lee el
// código, sin base: falla con una consulta nueva que borre o vacíe texto sin clasificar, con una llamada a una de las que
// eliminan desde una función que no pide la segunda persona y con SQL de borrado escrito a mano fuera de las consultas.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// textErasingSQL casa con lo que quita texto de la conversación o de una propuesta, o escribe encima de él.
var textErasingSQL = regexp.MustCompile(`(?is)\b(DELETE\s+FROM|TRUNCATE(\s+TABLE)?)\s+(conv_comments|conv_revisions|conv_events|discussions|issues|proposals|proposal_revisions|proposal_changes)\b` +
	`|\bUPDATE\s+(conv_revisions|conv_events)\s+(\w+\s+)?SET\b` +
	`|\bUPDATE\s+conv_comments\s+(\w+\s+)?SET\b[^;]*?\bbody\s*=` +
	`|\bUPDATE\s+proposal_changes\s+(\w+\s+)?SET\b[^;]*?\b(new_content|diff)\s*=` +
	`|\bUPDATE\s+trunk_index\s+(\w+\s+)?SET\b[^;]*?\bmotive\s*=` +
	`|\bUPDATE\s+land_reviews\s+(\w+\s+)?SET\b[^;]*?\bbody\s*=`)

// copyScrubber es el nombre de las consultas que quitan las copias de un texto (avisos, eventos, entregas, motivos): también
// borran, aunque no toquen la conversación.
var copyScrubber = regexp.MustCompile(`^Scrub`)

// erasingQueries eliminan para siempre: quien las llama pide la segunda persona (o es una excepción de erasingCallers).
var erasingQueries = []string{"PurgeRevision", "EmptyDeletedBody", "PurgeComment", "DeleteRevisionsOfComment", "SetEventData",
	"DeleteProposalContent", "PurgeEnteredContent",
	// Las copias de un comentario, de un título y del motivo que lo lleva.
	"ScrubCommentNotices", "ScrubCommentInbox", "ScrubCommentEvents", "ScrubCommentDeliveries",
	"ScrubIssueTitleDeliveries", "ScrubSubjectTitleDeliveries",
	// La copia del título que se llevó la discusión nacida de un issue.
	"ScrubDiscussionIssueTitle", "ScrubTransferredDiscussionIssueTitle",
	"ScrubProposalTitleNotices", "ScrubProposalTitleEvents", "ScrubProposalTitleMarks", "ScrubProposalTitleDeliveries", "ScrubProposalTitleBatches",
	"ScrubProposalSubjectTitleDeliveries", "ScrubRevertedNotices", "ScrubRevertedEvents", "ScrubRevertedDeliveries", "SetTrunkMotive",
	"ScrubProposalMotiveIndex", "ScrubProposalMotiveEvents", "ScrubProposalMotiveNotices", "ScrubProposalMotiveDeliveries",
	"ScrubProposalMotiveReleases",
	// Los textos de revisión y sus copias.
	"PurgeReviewBody", "PurgeReviewResolution", "ScrubReviewEvents", "ScrubReviewNotices",
	// Quien citaba lo que se vuelve a eliminar tras un respaldo.
	"UnquoteCommentBody", "UnquoteRevisionBody", "UnquoteReviewEvents",
	// La copia que deja convertir una discusión en issue.
	"ReplaceCopiedBody", "ReplaceCopiedRevision"}

// otherTextQueries casan con textErasingSQL y no son eliminar lo de otra persona. Cada una con su porqué.
var otherTextQueries = map[string]string{
	"PruneRevisions":            "tope automático del historial; conserva lo que otra persona escribió encima",
	"DiscardPendingComments":    "borradores de una revisión sin publicar, de quien la descarta",
	"DeletePendingComment":      "borrador sin publicar, solo de su autor",
	"BajaPreferencias":          "baja de la cuenta, pedida por su dueño: sus borradores",
	"BajaPropuestas":            "baja de la cuenta, pedida por su dueño: el contenido que pagaba",
	"BajaFirmas":                "baja de la cuenta: cambia la firma, no el texto",
	"RenameSignatures":          "cambio de nombre de usuario: cambia el nombre copiado junto a lo que hizo, no el texto",
	"UpdateCommentBody":         "edición: lo anterior queda en el historial",
	"UpdateDescription":         "edición: lo anterior queda en el historial",
	"SetImportedDescription":    "llena la descripción de lo que se importa",
	"SetImportedDescriptions":   "lo mismo por tandas, y solo las vacías: las que acaba de crear la importación",
	"SetTransferredDescription": "llena la descripción del issue trasladado",
	"SetImportedText":           "enlaces e imágenes de un texto importado sin eliminar y sin tocar desde que se leyó: lo eliminado no casa",
	"SetImportedTexts":          "lo mismo que SetImportedText por tandas, con sus mismas condiciones",
	"SetImportedWikiText":       "lo mismo en una página de wiki que nadie ha tocado desde que vino",
	"DeleteConvEvent":           "undoLabel: poner y quitar la misma etiqueta borra la entrada propia anterior; solo lleva la etiqueta",
	"DeleteRemovalRevision":     "al restaurar sobra la copia que guardó el borrado: el texto vuelve a su sitio",
}

// erasingCallers son las funciones que llaman a erasingQueries sin la segunda persona, y lo que tienen que usar en su lugar.
var erasingCallers = map[string]struct{ must, why string }{
	"proposals.purge": {"ListChargedRevisions", "Ajustes → Espacio: borra solo el contenido que paga quien lo pide"},
	// Volver a eliminar al restaurar un respaldo: solo lo que dice la lista, que se firmó al eliminarlo (purgados.go).
	"conv.ReapplyPurge":        {"purgados", "conversación y revisiones"},
	"web.cleanQuoter":          {"withoutQuote", "tras un respaldo: solo cambia la cita de lo que se vuelve a eliminar"},
	"web.cleanReviews":         {"withoutQuote", "tras un respaldo: solo cambia la cita de lo que se vuelve a eliminar"},
	"issues.ReapplyTitle":      {"purgados", "título de issue"},
	"proposals.ReapplyTitle":   {"purgados", "título de propuesta"},
	"proposals.ReapplyContent": {"purgados", "contenido de una propuesta"},
}

type goFunc struct {
	dir, name string
	refs      map[string]bool
}

func (f *goFunc) id() string { return f.dir + "." + f.name }

func TestTodaEliminacionPideLaSegundaPersona(t *testing.T) {
	queries := readQueries(t, filepath.Join("..", "store", "queries"))
	for name, body := range queries {
		if !textErasingSQL.MatchString(body) && !copyScrubber.MatchString(name) {
			continue
		}
		if _, ok := otherTextQueries[name]; !ok && !contains(erasingQueries, name) {
			t.Errorf("la consulta %s borra o vacía texto y no está clasificada: si elimina, va en erasingQueries y quien la llame pasa por conv.SecondPerson", name)
		}
	}
	for _, name := range erasingQueries {
		if queries[name] == "" {
			t.Errorf("erasingQueries nombra %s, que no existe", name)
		}
	}

	funcs, literals := readGo(t, "..", filepath.Join("..", "..", "cmd"))
	for where, text := range literals {
		if textErasingSQL.MatchString(text) {
			t.Errorf("%s: SQL que borra texto escrito a mano; va en internal/store/queries, donde esta prueba lo ve", where)
		}
	}
	byDir := map[string][]*goFunc{}
	for _, f := range funcs {
		byDir[f.dir] = append(byDir[f.dir], f)
	}

	// guarded: pide la segunda persona, es una excepción declarada, o es una función sin exportar a la que solo llaman
	// funciones que lo cumplen.
	var guarded func(f *goFunc, seen map[*goFunc]bool) bool
	guarded = func(f *goFunc, seen map[*goFunc]bool) bool {
		if f.refs["SecondPerson"] {
			return true
		}
		if e, ok := erasingCallers[f.id()]; ok {
			return f.refs[e.must]
		}
		if ast.IsExported(f.name) || seen[f] {
			return false
		}
		seen[f] = true
		defer delete(seen, f)
		callers := 0
		for _, c := range byDir[f.dir] {
			if c == f || !c.refs[f.name] {
				continue
			}
			callers++
			if !guarded(c, seen) {
				return false
			}
		}
		return callers > 0
	}

	used := map[string]bool{}
	for _, f := range funcs {
		for _, q := range erasingQueries {
			if !f.refs[q] {
				continue
			}
			used[q] = true
			if !guarded(f, map[*goFunc]bool{}) {
				t.Errorf("%s usa %s sin pasar por conv.SecondPerson: eliminar el texto de otra persona pide una segunda (D111)", f.id(), q)
			}
		}
	}
	for _, q := range erasingQueries {
		if !used[q] {
			t.Errorf("ninguna función usa %s: la prueba no está viendo las llamadas", q)
		}
	}

	// La función común decide con MayPurge.
	for _, f := range byDir["conv"] {
		if f.name == "SecondPerson" {
			if !f.refs["MayPurge"] {
				t.Error("SecondPerson ya no decide con MayPurge")
			}
			return
		}
	}
	t.Error("no existe conv.SecondPerson")
}

// Lo que vuelve a eliminar la lista no pide la segunda persona: solo lo puede llamar quien la aplica al arrancar, o quien
// administra al confirmarlo en «Borrados restaurados».
func TestVolverAEliminarSoloDesdeElArranque(t *testing.T) {
	funcs, _ := readGo(t, "..", filepath.Join("..", "..", "cmd"))
	calls := map[string]string{"ReapplyPurge": "web.reapplyPurge", "ReapplyTitle": "web.reapplyPurge", "ReapplyContent": "web.reapplyPurge",
		"reapplyPurge": "web.applyPurge", "applyPurge": "web.ReapplyPurged web.adminQuarantinePurge", "ReapplyPurged": "main.serve"}
	seen := map[string]bool{}
	for _, f := range funcs {
		for name, only := range calls {
			if !f.refs[name] || f.name == name {
				continue
			}
			dir := f.dir
			if dir == "jighub" {
				dir = "main"
			}
			if got := dir + "." + f.name; !slices.Contains(strings.Fields(only), got) {
				t.Errorf("%s llama a %s: elimina sin la segunda persona y solo lo aplica %s", got, name, only)
			}
			seen[name] = true
		}
	}
	if len(seen) != len(calls) {
		t.Errorf("la prueba no está viendo las llamadas: %v", seen)
	}
}

// Quién puede firmar (persona con su sesión: ni token ni agente) lo decide la web, en purgerOrFail. Por eso el borrado a
// petición solo se llama desde manejadores que pasan por ella: una ruta de la API o del MCP rompe esta prueba.
func TestElBorradoSoloSePideDesdeLaWebConPersona(t *testing.T) {
	funcs, _ := readGo(t, "..", filepath.Join("..", "..", "cmd"))
	gates := map[string]bool{"purgerOrFail": true}
	for _, f := range funcs {
		if f.dir == "web" && f.refs["purgerOrFail"] && f.name == "propTitlesRight" {
			gates[f.name] = true
		}
	}
	service := map[string]bool{"conv": true, "issues": true, "proposals": true}
	seen := 0
	for _, f := range funcs {
		if service[f.dir] {
			continue
		}
		for _, call := range []string{"PurgeVersion", "PurgeTitle", "PurgeBy", "EmptyTrash", "SecondPerson", "PurgeReviewText", "PurgeBatchSummary"} {
			if !f.refs[call] {
				continue
			}
			seen++
			gated := false
			for gate := range gates {
				gated = gated || f.refs[gate]
			}
			if f.dir != "web" || !gated {
				t.Errorf("%s llama a %s sin pasar por la puerta de la web: un token o un agente podría firmar una eliminación (D111)", f.id(), call)
			}
		}
	}
	if seen == 0 {
		t.Error("la prueba no está viendo las llamadas")
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// readQueries son las consultas de sqlc por su nombre, sin los comentarios.
func readQueries(t *testing.T, dir string) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no encuentro las consultas en %s: %v", dir, err)
	}
	comment := regexp.MustCompile(`(?m)^\s*--.*$`)
	name := regexp.MustCompile(`(?m)^-- name: (\w+)`)
	out := map[string]string{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		marks := name.FindAllStringSubmatchIndex(s, -1)
		for i, m := range marks {
			end := len(s)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			out[s[m[2]:m[3]]] = comment.ReplaceAllString(s[m[0]:end], "")
		}
	}
	return out
}

// readGo son las funciones del código que se entrega (sin pruebas ni lo que genera sqlc), con lo que nombra cada una, y sus
// cadenas literales.
func readGo(t *testing.T, roots ...string) ([]*goFunc, map[string]string) {
	t.Helper()
	var funcs []*goFunc
	literals := map[string]string{}
	fset := token.NewFileSet()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, ".sql.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if s, err := strconv.Unquote(lit.Value); err == nil {
						literals[fset.Position(lit.Pos()).String()] = s
					}
				}
				return true
			})
			dir := filepath.Base(filepath.Dir(path))
			for _, decl := range file.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				f := &goFunc{dir: dir, name: fd.Name.Name, refs: map[string]bool{}}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch x := n.(type) {
					case *ast.SelectorExpr:
						f.refs[x.Sel.Name] = true
					case *ast.Ident:
						f.refs[x.Name] = true
					}
					return true
				})
				funcs = append(funcs, f)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return funcs, literals
}
