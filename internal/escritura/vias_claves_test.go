package escritura_test

// Las vías por las que entra contenido al código, todas, y qué freno de claves tiene cada una. La prueba lee el código: una
// operación nueva de jig que meta contenido, o una función nueva que lo arme o lo mande, la hace fallar hasta que se apunte
// aquí con el freno que la cubre o la razón por la que no le hace falta.

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/escritura"
	"jighub/internal/reglaclaves"
)

// opsConContenido son las operaciones de jig que meten contenido en un proyecto.
var opsConContenido = []string{"blob_put", "graft", "land", "project_copy", "project_create", "revert"}

// opsSinContenido son las demás: leer (también contenidos, como `cat` y `trunk_blobs`), decidir sobre lo que ya está o
// administrar.
var opsSinContenido = []string{
	"approval", "approval_policy", "approvals", "approve", "blame", "blob_missing", "board", "cat", "code_search", "concerns", "cuts",
	"cuts_resolve", "derivatives", "diff", "events", "folders", "freeze_remove", "freeze_set", "freezes", "gc", "git_bundle",
	"git_index", "git_mirror", "job_cancel", "job_status", "job_submit", "log", "mark_create", "mark_delete", "mark_move",
	"markers", "note", "notices", "ping", "project_access", "project_delete", "project_group", "project_info", "project_quota",
	"projects", "push_state", "push_unlink", "queue", "reject", "runner_list", "runner_revoke", "runner_revoked", "runs", "search", "show", "stats", "task_list", "tests",
	"token_revoke", "tree", "trunk_blobs", "trunk_close", "trunk_create", "trunks", "usage", "verify_cancel", "verify_status", "why", "zone_for",
}

// embudos son las funciones de jighub por las que el contenido llega a las de arriba.
var embudos = []string{"ApplyPull", "ApplySuggestion", "ApplySuggestionToChange", "Propose", "commitBuilt", "commitFor", "saveRequest"}

// tiposConContenido son los que llevan archivos hacia jig: quien arma uno está metiendo contenido.
var tiposConContenido = []string{"escritura.Change", "escritura.Request", "jigd.LandFile", "jigd.SourceFile", "proposals.FileInput", "proposals.SourceInput"}

type via struct {
	frena  []string // «archivo:función» que mira si hay claves
	casos  []string // pruebas que mandan una clave de mentira por esta vía
	exenta string   // por qué no le hace falta
}

func conFreno(casos []string, frena ...string) via { return via{frena: frena, casos: casos} }

func exenta(por string) via { return via{exenta: por} }

func pruebas(nombres ...string) []string { return nombres }

const (
	frenoDeLaAPI     = "internal/api/commits.go:commit"
	frenoDeEscribir  = "internal/web/code_formato_marcar.go:saveRequest"
	frenoDeProponer  = "internal/web/propuestas.go:inputFromForm"
	frenoDeProponerA = "internal/api/propuestas.go:inputOf"
	frenoDelParche   = "internal/proposals/proposals.go:fromPatch" // lo que solo se ve con el archivo de antes
	frenoDeSubir     = "internal/web/code_subir.go:uploadSave"
	frenoDelEditor   = "internal/web/code_edicion.go:editPost"
	frenoDeVarios    = "internal/web/code_varios.go:variosPost"
	frenoSugerencia  = "internal/proposals/sugerencia.go:ApplySuggestion"
	frenoSugerirEnN  = "internal/proposals/sugerencia.go:ApplySuggestionToChange"
	frenoDelDerivado = "internal/proposals/proposals.go:Prepare" // lo de un derivado, que entró allí sin pasar por jighub
)

const (
	noEscribe   = "no arma ni manda contenido: solo coincide el nombre"
	soloArma    = "arma los cambios; quien la llama los pasa por el freno antes de mandarlos"
	yaEnElTron  = "el contenido ya estaba en el historial de jig (se mueve, se copia, se trae o se deshace): no entra nada nuevo"
	yaPropuesto = "lleva lo que la propuesta ya tiene, y eso pasó el freno al proponerse"
	ensayo      = "pregunta a jig qué pasaría, sin escribir"
	soloFormato = "anota un @N en la lista de cambios de formato: el contenido lo arma jighub (y además pasa por Request.Check)"
)

var (
	porLaAPI     = pruebas("TestCommitsAPI", "TestViaClaveEscribirPorLaAPI")
	restaurarAPI = pruebas("TestViaClaveRestaurarPorLaAPI")
	enLaAPI      = pruebas("TestUnaPropuestaConUnaClaveSeDetiene", "TestViaClaveParcheCambiaElCuerpo")
	enElForm     = pruebas("TestElFormularioDePropuestaDetieneUnaClave")
	enElEditor   = pruebas("TestElEditorDetieneUnaClave", "TestViaClaveProponerDesdeElEditor")
	enVarios     = pruebas("TestViaClaveVarios")
	alSubir      = pruebas("TestSubirSecretoEnElContenidoDiceArchivoYLinea", "TestViaClaveSubirProponiendo")
	alReemplazar = pruebas("TestViaClaveReemplazar")
	alRestaurar  = pruebas("TestViaClaveRestaurarArchivo")
	laCarpeta    = pruebas("TestRestaurarCarpetaPideConfirmarSecretos")
	dePlantilla  = pruebas("TestPlantillaConUnaClaveNoSeCopia")
	deDerivado   = pruebas("TestViaClaveProponerDesdeUnDerivado")
	alCrear      = pruebas("TestViaClaveCrearProyecto")
	alParchear   = pruebas("TestViaClaveAplicarUnParche")
	sugeridas    = pruebas("TestUnaSugerenciaConUnaClaveNoEntraAlTronco", "TestAplicarUnaSugerenciaConUnaClaveSeDetiene", "TestElBotonDeSugerenciaDetieneUnaClave")
)

// vias es el censo: una entrada por cada función que arma o manda contenido.
var vias = map[string]via{
	// API (y por ella, MCP y jh, que no hablan con jig)
	"internal/api/commits.go:request":                               exenta(soloArma),
	"internal/api/commits.go:commit":                                conFreno(porLaAPI, frenoDeLaAPI),
	"internal/api/restaurar.go:restoreFile":                         conFreno(restaurarAPI, frenoDeLaAPI),
	"internal/api/restaurar.go:restoreFolder":                       conFreno(porLaAPI, frenoDeLaAPI),
	"internal/api/reemplazar.go:replaceApply":                       conFreno(porLaAPI, frenoDeLaAPI),
	"internal/api/mover.go:movePaths":                               exenta(yaEnElTron),
	"internal/api/autoria_formato_marcar.go:changeFormatOnly":       exenta(soloFormato),
	"internal/api/propuestas.go:inputOf":                            conFreno(enLaAPI, frenoDeProponerA, frenoDelParche),
	"internal/api/propuestas.go:propCreate":                         conFreno(enLaAPI, frenoDeProponerA, frenoDelParche),
	"internal/api/propuestas_sugerencias.go:propApplySuggestions":   conFreno(sugeridas, frenoSugerencia),
	"internal/api/propuestas_sugerencias.go:changeApplySuggestions": conFreno(sugeridas, frenoSugerirEnN),
	"internal/api/issues_importar.go:csvByHeader":                   exenta(noEscribe),

	// Web
	"internal/web/code_edicion.go:editLand":                    conFreno(enElEditor, frenoDelEditor),
	"internal/web/code_edicion.go:editPropose":                 conFreno(enElEditor, frenoDelEditor),
	"internal/web/code_varios.go:variosSave":                   conFreno(enVarios, frenoDeVarios),
	"internal/web/code_varios.go:variosLandFiles":              exenta(soloArma),
	"internal/web/code_restaurar.go:restoreSave":               conFreno(alRestaurar, "internal/web/code_restaurar.go:restorePost"),
	"internal/web/code_restaurar_carpeta.go:restoreFolderPost": conFreno(laCarpeta, frenoDeEscribir),
	"internal/web/code_reemplazar.go:replacePost":              conFreno(alReemplazar, frenoDeEscribir),
	"internal/web/code_reemplazar_org.go:replaceOrgOne":        conFreno(alReemplazar, frenoDeEscribir),
	"internal/web/code_formato_marcar.go:formatPost":           exenta(soloFormato),
	"internal/web/code_formato_marcar.go:saveRequest":          conFreno(alReemplazar, frenoDeEscribir),
	"internal/web/code_subir.go:uploadSave":                    conFreno(alSubir, frenoDeSubir),
	"internal/web/code_subir.go:uploadPropose":                 conFreno(alSubir, frenoDeSubir),
	"internal/web/code_gestion.go:gestionLand":                 exenta(yaEnElTron),
	"internal/web/code_gestion.go:gestionPropose":              exenta(yaEnElTron),
	"internal/web/propuestas.go:inputFromForm":                 conFreno(enElForm, frenoDeProponer, frenoDelParche),
	"internal/web/propuestas.go:propCreate":                    conFreno(enElForm, frenoDeProponer, frenoDelParche),
	"internal/web/sugerencias.go:propSuggestion":               conFreno(sugeridas, frenoSugerencia),
	"internal/web/sugerencias.go:changeSuggestion":             conFreno(sugeridas, frenoSugerirEnN),
	"internal/web/sugerencias_lote.go:propSuggestionsApply":    conFreno(sugeridas, frenoSugerencia),
	"internal/web/sugerencias_lote.go:changeSuggestionsApply":  conFreno(sugeridas, frenoSugerirEnN),
	"internal/web/issues_cargar.go:issueLoadPropose":           exenta(noEscribe),
	"internal/web/issues_importar_csv.go:issueCSVPreview":      exenta(noEscribe),

	// Aplicar un parche (POST …/commits con patch, la web, MCP y jh)
	"internal/escritura/parche.go:FromPatch":      conFreno(alParchear, "internal/escritura/parche.go:FromPatch", frenoDelParche),
	"internal/escritura/parche.go:Request":        exenta(soloArma),
	"internal/api/parche_aplicar.go:patchRequest": conFreno(alParchear, "internal/escritura/parche.go:FromPatch", frenoDelParche),
	"internal/web/code_parche.go:patchPost":       conFreno(alParchear, "internal/escritura/parche.go:FromPatch", frenoDelParche),

	// Lo que comparten
	"internal/escritura/escritura.go:Land":     conFreno(porLaAPI, frenoDeLaAPI, frenoDeEscribir),
	"internal/escritura/escritura.go:Propose":  conFreno(porLaAPI, frenoDeLaAPI, frenoDeEscribir),
	"internal/escritura/carpeta.go:Load":       exenta(soloArma),
	"internal/escritura/mover.go:Load":         exenta(soloArma),
	"internal/escritura/formato.go:FormatList": exenta(soloArma),
	"internal/reemplazo/plan.go:Changes":       exenta(soloArma),

	// Proyectos nuevos, plantillas y derivados
	"internal/cambiomotor/cambiomotor.go:Replace":               exenta("si el proyecto de jig no existe lo crea vacío, sin archivos: no manda contenido; la historia llega aparte, con jig push"),
	"internal/onboarding/service.go:Create":                     conFreno(alCrear, "internal/onboarding/service.go:Create"),
	"internal/onboarding/desde_plantilla.go:CreateFromTemplate": conFreno(dePlantilla, "internal/onboarding/desde_plantilla.go:readTemplate"),
	"internal/onboarding/desde_plantilla.go:readTemplate":       conFreno(dePlantilla, "internal/onboarding/desde_plantilla.go:readTemplate"),
	"internal/community/forks.go:Fork":                          exenta(yaEnElTron),

	// Propuestas: desde un derivado (web, API, MCP y jh), unir, poner al día, sugerencias
	"internal/proposals/origen.go:ResolveSource":               conFreno(deDerivado, frenoDelDerivado),
	"internal/proposals/aldia.go:planPull":                     exenta(yaEnElTron),
	"internal/proposals/sugerencia.go:ApplySuggestion":         conFreno(sugeridas, frenoSugerencia),
	"internal/proposals/sugerencia.go:ApplySuggestionToChange": conFreno(sugeridas, frenoSugerirEnN),
	"internal/proposals/conservar.go:editsToKeep":              exenta("solo lee la versión actual para juntarla: lo escrito en la propuesta ya pasó el freno al escribirse y lo del derivado lo mira frenoDelDerivado"),
	"internal/proposals/editor.go:keepUnshown":                 exenta("conserva lo que la versión anterior ya tenía, que pasó el freno; lo que envía el formulario lo mira inputFromForm"),
	"internal/proposals/proposals.go:rebase":                   exenta(yaPropuesto),
	"internal/proposals/merge.go:mergeByGraft":                 exenta(yaPropuesto),
	"internal/proposals/merge.go:mergeDirect":                  exenta(yaPropuesto),
	"internal/proposals/retenidas.go:ApproveHeld":              exenta(yaPropuesto), // se retiene ya comprobada y se abre por Create
	"internal/proposals/troncos.go:landFiles":                  exenta(soloArma),
	"internal/proposals/troncos.go:landRevision":               exenta(yaPropuesto),
	"internal/proposals/revertir.go:ProposeRevert":             exenta(yaEnElTron),
	"internal/proposals/aldia.go:ApplyPull":                    exenta(yaEnElTron),
	"internal/proposals/aldia_permisos.go:BringUpstream":       exenta(yaEnElTron),
	"internal/proposals/ensayo.go:rehearse":                    exenta(ensayo),
	"internal/proposals/ensayo.go:DelegatesAuthor":             exenta(ensayo),

	// Deshacer y llevar a troncos de versión
	"internal/revert/revert.go:Apply":    exenta(yaEnElTron),
	"internal/revert/revert.go:rehearse": exenta(ensayo),
	"internal/llevar/llevar.go:Apply":    exenta(yaEnElTron),
	"internal/llevar/llevar.go:Rehearse": exenta(ensayo),

	// Miran el injerto de una aprobación (su método Graft): no mandan nada a jig.
	"internal/approvals/troncos.go:grafted": exenta(noEscribe),
	"internal/llevar/llevar.go:pending":     exenta(noEscribe),

	// Markdown
	"internal/md/aparte.go:tableOf": exenta(noEscribe),
	"internal/md/refs.go:Transform": exenta(noEscribe),
}

func TestViaClaveTodasClasificadas(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	funcs := map[string]*ast.FuncDecl{} // «archivo:función», sin las pruebas
	tests := map[string]bool{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_templ.go") {
				return err
			}
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				switch {
				case !ok || fn.Body == nil:
				case strings.HasSuffix(p, "_test.go"):
					tests[fn.Name.Name] = true
				default:
					funcs[filepath.ToSlash(rel)+":"+fn.Name.Name] = fn
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Toda operación que jighub sabe pedir a jig está clasificada.
	sinks := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(funcs)) {
		if !strings.HasPrefix(key, "internal/jigd/") {
			continue
		}
		ast.Inspect(funcs[key].Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if _, name := callee(call); name != "Call" || len(call.Args) < 2 {
				return true
			}
			lit, ok := call.Args[1].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			op, _ := strconv.Unquote(lit.Value)
			switch {
			case slices.Contains(opsConContenido, op):
				sinks[funcs[key].Name.Name] = true
			case !slices.Contains(opsSinContenido, op):
				t.Errorf("%s pide a jig «%s», que no está en opsConContenido ni en opsSinContenido", key, op)
			}
			return true
		})
	}
	// Las de jigd que llaman a esas también meten contenido.
	for grew := true; grew; {
		grew = false
		for key, fn := range funcs {
			if !strings.HasPrefix(key, "internal/jigd/") || sinks[fn.Name.Name] {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if x, name := callee(call); x == "c" && sinks[name] {
						sinks[fn.Name.Name], grew = true, true
					}
				}
				return true
			})
		}
	}
	for _, must := range []string{"Land", "Graft", "Revert", "ProjectCreate", "ProjectCreateFiles"} {
		if !sinks[must] {
			t.Fatalf("no se reconoce %s como vía de jigd: la prueba dejó de ver el cliente", must)
		}
	}

	// 2. Toda función que arma o manda contenido está en el censo.
	found := map[string]bool{}
	for key, fn := range funcs {
		if strings.HasPrefix(key, "internal/jigd/") || strings.HasPrefix(key, "internal/jigdtest/") {
			continue
		}
		pkg := filepath.Base(filepath.Dir(key))
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				x, name := callee(n)
				props := name == "Create" && (strings.HasSuffix(x, "props") || strings.HasSuffix(x, "Props") || pkg == "proposals" && x == "s")
				if x != "" && (sinks[name] || props) || slices.Contains(embudos, name) {
					found[key] = true
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok && slices.Contains(tiposConContenido, x.Name+"."+n.Sel.Name) {
					found[key] = true
				}
			case *ast.CompositeLit:
				if id, ok := elem(n.Type).(*ast.Ident); ok && slices.Contains(tiposConContenido, pkg+"."+id.Name) {
					found[key] = true
				}
			}
			return true
		})
	}
	for _, key := range slices.Sorted(maps.Keys(found)) {
		if _, ok := vias[key]; !ok {
			t.Errorf("vía sin clasificar: %q arma o manda contenido al código. Pásala por el freno de claves y apúntala en vias (%s), o di por qué no le hace falta.", key, "internal/escritura/vias_claves_test.go")
		}
	}

	// 3. Lo apuntado sigue siendo verdad.
	for _, key := range slices.Sorted(maps.Keys(vias)) {
		v := vias[key]
		if !found[key] {
			t.Errorf("%q está en vias y ya no arma ni manda contenido: quítala", key)
		}
		if v.exenta != "" {
			continue
		}
		if len(v.frena) == 0 || len(v.casos) == 0 {
			t.Errorf("%q: sin razón de exención necesita dónde se frena y qué prueba lo demuestra", key)
		}
		for _, g := range v.frena {
			if fn := funcs[g]; fn == nil || !brakes(fn) {
				t.Errorf("%q: %q ya no mira si hay claves", key, g)
			}
		}
		for _, c := range v.casos {
			if !tests[c] {
				t.Errorf("%q: la prueba %s ya no existe", key, c)
			}
		}
	}
}

// callee da el nombre de lo que se llama y el último nombre de lo que va delante («» si no va nada).
func callee(call *ast.CallExpr) (x, name string) {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return "", f.Name
	case *ast.SelectorExpr:
		switch r := f.X.(type) {
		case *ast.Ident:
			return r.Name, f.Sel.Name
		case *ast.SelectorExpr:
			return r.Sel.Name, f.Sel.Name
		case *ast.CallExpr:
			return "()", f.Sel.Name
		}
		return "?", f.Sel.Name
	}
	return "", ""
}

// elem es el tipo de los elementos de una lista o el propio tipo.
func elem(t ast.Expr) ast.Expr {
	if a, ok := t.(*ast.ArrayType); ok {
		return a.Elt
	}
	return t
}

// brakes dice si la función llama a alguno de los detectores de claves o mira lo que se confirmó.
func brakes(fn *ast.FuncDecl) (yes bool) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			switch x, name := callee(n); {
			case slices.Contains([]string{"AddedSecret", "ProposalSecrets", "brakeSecrets", "hasSecret", "looksSecret", "secretLine", "variosClaves"}, name),
				x == "claves" && name == "Scan", x == "req" && name == "Check":
				yes = true
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "Secrets" { // la subida: lo que se confirmó en el formulario
				yes = true
			}
		}
		return !yes
	})
	return yes
}

// La regla común mira todo lo que entra, no solo el principio; lo que no puede mirar entero pide confirmación.
func TestViaClaveDespuesDe64K(t *testing.T) {
	key := "AKIA" + "Q7RXM2PL9KD4WZTN" // de mentira, armada aquí
	before := strings.Repeat("una línea sin nada\n", 8000)
	late := []byte(before + "k = " + key + "\n")
	if len(before) <= 64<<10 {
		t.Fatalf("la clave no queda lejos: %d", len(before))
	}
	if line, kind := escritura.SecretLine("a.txt", late); line != 8001 || kind == "" {
		t.Errorf("SecretLine: %d %q", line, kind)
	}
	if got := escritura.AddedSecret(reglaclaves.Rule{}, "a.txt", []byte(before), late, false); !strings.HasPrefix(got, "a.txt, línea 8001") || strings.Contains(got, key) {
		t.Errorf("AddedSecret: %q", got)
	}
	if got := escritura.AddedSecret(reglaclaves.Rule{}, "a.txt", late, append([]byte("otra\n"), late...), false); got != "" {
		t.Errorf("la que ya estaba no se vuelve a pedir: %q", got)
	}
	limits := escritura.Limits{Files: 1, Bytes: 2 * escritura.SecretScanMax, FileBytes: 2 * escritura.SecretScanMax}
	huge := make([]byte, escritura.SecretScanMax+1)
	for name, content := range map[string][]byte{"con la clave lejos": late, "demasiado grande": huge} {
		req := escritura.Request{Base: 1, Motive: "x", Changes: []escritura.Change{{Path: "a.txt", Content: content}}}
		var no *escritura.Refusal
		if err := req.Check(limits); !errors.As(err, &no) || no.Code != "possible_secret" {
			t.Errorf("escribir, %s: %v", name, err)
		}
		files := []escritura.Change{{Path: "a.txt", Content: content}}
		if escritura.ProposalSecrets(reglaclaves.Rule{}, files, "", nil) == nil {
			t.Errorf("proponer, %s: entró sin confirmar", name)
		}
		if escritura.AddedSecret(reglaclaves.Rule{}, "a.txt", nil, content, false) == "" {
			t.Errorf("editar o sugerir, %s: entró sin confirmar", name)
		}
	}
}
