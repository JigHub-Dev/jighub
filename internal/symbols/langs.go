package symbols

import "strings"

// Reglas por lenguaje para el motor de llaves (brace.go). Cada expresión empieza en `^` sobre la línea ya enmascarada.

var braceLangs = map[string]langDef{
	JavaScript: jsLang,
	TypeScript: jsLang,
	Rust:       rustLang,
	C:          cLang,
	Cpp:        cLang,
	Java:       javaLang,
	CSharp:     csharpLang,
	Kotlin:     kotlinLang,
	Swift:      swiftLang,
	PHP:        phpLang,
	Shell:      shellLang,
}

const jsName = `[A-Za-z_$][\w$]*`

var jsLang = langDef{
	mask: maskJS,
	skipNames: set("if", "for", "while", "switch", "catch", "return", "function", "new", "typeof", "await", "yield", "delete", "void", "throw",
		"with", "do", "else", "super", "import", "require"),
	rules: []rule{
		{re: rx(`^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?class\s+(` + jsName + `)`), kind: KindClass, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?interface\s+(` + jsName + `)`), kind: KindInterface, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?(?:const\s+)?enum\s+(` + jsName + `)`), kind: KindEnum, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?(?:namespace|module)\s+(` + jsName + `(?:\.` + jsName + `)*)`), kind: KindModule, ctx: cTop, name: 1, open: scopeNamespace},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?type\s+(` + jsName + `)\s*(?:<[^=]*>)?\s*=`), kind: KindType, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:async\s+)?function\s*\*?\s*(` + jsName + `)`), kind: KindFunc, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?(?:const|let|var)\s+(` + jsName + `)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|` + jsName + `\s*=>)`), kind: KindFunc, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?const\s+(` + jsName + `)`), kind: KindConst, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:export\s+)?(?:declare\s+)?(?:let|var)\s+(` + jsName + `)`), kind: KindVar, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:module\.)?exports\.(` + jsName + `)\s*=`), kind: KindVar, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:(?:public|private|protected|static|readonly|override|async|declare|accessor)\s+)*(#?` + jsName + `)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:\([^)]*\)\s*(?::[^=]+)?=>|` + jsName + `\s*=>)`), kind: KindMethod, ctx: cMember, name: 1},
		{re: rx(`^\s*(?:(?:public|private|protected|static|readonly|abstract|override|async|get|set|declare|accessor)\s+)*\*?\s*(#?` + jsName + `)\s*\??\s*(?:<[^>]*>)?\s*\(`), kind: KindMethod, ctx: cMember, name: 1},
	},
}

const rsVis = `(?:pub(?:\s*\([^)]*\))?\s+)?`

var rustLang = langDef{
	mask:      maskRust,
	skipNames: set(),
	rules: []rule{
		{re: rx(`^\s*` + rsVis + `(?:default\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+)?fn\s+(\w+)`), kind: KindFunc, member: KindMethod, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + rsVis + `struct\s+(\w+)`), kind: KindStruct, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*` + rsVis + `enum\s+(\w+)`), kind: KindEnum, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*` + rsVis + `union\s+(\w+)`), kind: KindStruct, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*` + rsVis + `(?:unsafe\s+)?trait\s+(\w+)`), kind: KindTrait, ctx: cBoth, name: 1, open: scopeContainer},
		{re: rx(`^\s*` + rsVis + `type\s+(\w+)`), kind: KindType, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + rsVis + `(?:const|static)\s+(?:mut\s+)?([A-Za-z_]\w*)\s*:`), kind: KindConst, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + rsVis + `mod\s+(\w+)`), kind: KindModule, ctx: cTop, name: 1, open: scopeNamespace},
		{re: rx(`^\s*(?:#\[macro_export\]\s*)?macro_rules!\s*(\w+)`), kind: KindMacro, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:unsafe\s+)?impl(?:\s*<[^>]*(?:<[^>]*>[^>]*)*>)?\s+(?:[^{]*?\s+for\s+)?&?(?:\w+::)*(\w+)`), kind: "", ctx: cTop, name: 1, open: scopeContainer},
	},
}

const cType = `[A-Za-z_][\w:<>,\s\*&]*?`

// aceptaFuncC filtra lo que no es una función en C y C++: macros, llamadas sueltas y palabras reservadas.
func aceptaFuncC(a accept) bool {
	if isMacroName(a.base) {
		return false
	}
	if a.prefix == "" {
		return strings.Contains(a.name, "::") || a.member || (a.inFuncCol && !endsSemi(a.line))
	}
	switch firstWord(a.prefix) {
	case "return", "else", "new", "delete", "throw", "goto", "case", "typedef", "using", "namespace", "if", "while", "for", "switch", "do", "sizeof":
		return false
	}
	return true
}

var cLang = langDef{
	mask: maskC,
	cpp:  true,
	skipNames: set("if", "while", "for", "switch", "return", "sizeof", "else", "do", "catch", "defined", "static_assert", "alignof", "decltype",
		"typeof", "__attribute__", "__declspec", "throw", "new", "delete", "case", "assert"),
	kindMap: map[string]string{"struct": KindStruct, "union": KindStruct, "enum": KindEnum, "enum class": KindEnum, "enum struct": KindEnum, "class": KindClass},
	rules: []rule{
		{re: rx(`^\s*#\s*define\s+([A-Za-z_]\w*)`), kind: KindMacro, ctx: cBoth, name: 1},
		{re: rx(`^\s*typedef\s+[^;(]*\(\s*\*\s*([A-Za-z_]\w*)\s*\)`), kind: KindType, ctx: cTop, name: 1},
		{re: rx(`^\s*typedef\s+(?:struct|union|enum)\s*\{?\s*$`), ctx: cTop, open: scopeContainer, anon: true},
		{re: rx(`^\s*namespace\s*\{`), ctx: cTop, open: scopeNamespace},
		{re: rx(`^\s*extern\s*\{`), ctx: cTop, open: scopeNamespace},
		{re: rx(`^\s*(?:inline\s+)?namespace\s+([A-Za-z_]\w*(?:::[A-Za-z_]\w*)*)\s*\{?\s*$`), kind: KindModule, ctx: cTop, name: 1, open: scopeNamespace},
		{re: rx(`^\s*(?:typedef\s+)?(?:template\s*<[^>]*>\s*)?(struct|union|enum\s+class|enum\s+struct|enum|class)\s+([A-Za-z_]\w*)\s*(?:final\s*)?(?::[^;{(]*)?\s*(?:\{.*)?$`), kind: KindStruct, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*typedef\s+[^;{]*?([A-Za-z_]\w*)\s*(?:\[[^\]]*\])?\s*;`), kind: KindType, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:template\s*<[^>]*>\s*)?(?:(?:static|inline|extern|virtual|constexpr|explicit|friend|const|volatile|unsigned|signed|struct|enum|class|typename|noexcept|override|__\w+)\s+)*(?:` + cType + `[\s\*&]+)?((?:[A-Za-z_]\w*::)*~?[A-Za-z_]\w*)\s*\(`), kind: KindFunc, member: KindMethod, ctx: cBoth, name: 1, accept: aceptaFuncC},
		{re: rx(`^\s*(?:static\s+|inline\s+|extern\s+)*(?:constexpr|const)\s+` + cType + `[\s\*&]+([A-Za-z_]\w*)\s*(?:=|\{|\[)`), kind: KindConst, ctx: cBoth, name: 1},
	},
}

const javaMods = `(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|abstract|static|final|sealed|non-sealed|synchronized|native|default|strictfp)\s+)*`

var javaLang = langDef{
	mask:      maskJava,
	skipNames: set("if", "for", "while", "switch", "catch", "return", "new", "throw", "synchronized", "super", "this", "try", "assert"),
	kindMap:   map[string]string{"class": KindClass, "interface": KindInterface, "enum": KindEnum, "record": KindClass, "@interface": KindInterface},
	rules: []rule{
		{re: rx(`^\s*` + javaMods + `(class|interface|enum|record|@interface)\s+([A-Za-z_$][\w$]*)`), kind: KindClass, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*(?:(?:public|protected|private)\s+)?static\s+final\s+[\w$<>\[\],.?\s]+?\s+([A-Za-z_$][\w$]*)\s*=`), kind: KindConst, ctx: cMember, name: 1},
		{re: rx(`^\s*` + javaMods + `(?:<[^>]+>\s+)?(?:[\w$.<>\[\]?,\s]+?\s+)?([A-Za-z_$][\w$]*)\s*\(`), kind: KindMethod, ctx: cMember, name: 1, accept: func(a accept) bool { return !isMacroName(a.base) }},
	},
}

// C#. Los atributos van delante en la misma línea; los tipos pueden llevar genéricos, arreglos y `?`, pero no tuplas.
const (
	csAttr = `(?:\[[^\]]*\]\s*)*`
	csMod  = `(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|ref|unsafe|new|virtual|override|async|extern|volatile|required|file)`
	csMods = csAttr + `(?:` + csMod + `\s+)*`
	csType = `[\w.<>\[\]?,\s]+?`
)

// aceptaMetodoCS descarta una expresión que sigue en su línea (`new Foo(`), que no es una declaración.
func aceptaMetodoCS(a accept) bool {
	switch firstWord(a.prefix) {
	case "new", "return", "await", "throw", "else":
		return false
	}
	return true
}

var csharpLang = langDef{
	mask: maskCSharp,
	skipNames: set("if", "for", "foreach", "while", "switch", "catch", "return", "new", "throw", "lock", "using", "fixed", "nameof", "typeof",
		"sizeof", "default", "base", "this", "when", "await", "yield", "checked", "unchecked", "stackalloc", "get", "set", "init", "add", "remove"),
	kindMap: map[string]string{"class": KindClass, "interface": KindInterface, "struct": KindStruct, "enum": KindEnum, "record": KindClass,
		"record class": KindClass, "record struct": KindStruct},
	rules: []rule{
		// `namespace A.B;` no abre ámbito (el `;` lo cancela); con llaves, sí.
		{re: rx(`^\s*namespace\s+([A-Za-z_][\w.]*)`), kind: KindModule, ctx: cTop, name: 1, open: scopeNamespace},
		{re: rx(`^\s*` + csMods + `(class|interface|struct|enum|record\s+struct|record\s+class|record)\s+([A-Za-z_]\w*)`), kind: KindClass, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*` + csMods + `delegate\s+` + csType + `\s+([A-Za-z_]\w*)\s*(?:<[^>()]*>)?\s*\(`), kind: KindType, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + csMods + `(?:const|static\s+readonly)\s+` + csType + `\s+([A-Za-z_]\w*)\s*(?:=|;)`), kind: KindConst, ctx: cMember, name: 1},
		{re: rx(`^\s*` + csMods + `event\s+` + csType + `\s+([A-Za-z_]\w*)\s*(?:;|=|\{|$)`), kind: KindVar, ctx: cMember, name: 1},
		{re: rx(`^\s*` + csMods + `(?:` + csType + `\s+)?(?:[A-Za-z_][\w.<>]*\.)?([A-Za-z_]\w*)\s*(?:<[^>()]*>)?\s*\(`), kind: KindMethod, ctx: cMember, name: 1, accept: aceptaMetodoCS},
		// Propiedades: con cuerpo en la misma línea, o (con algún modificador delante) la llave en la siguiente.
		{re: rx(`^\s*` + csMods + csType + `\s+([A-Za-z_]\w*)\s*(?:\{|=>)`), kind: KindVar, ctx: cMember, name: 1},
		{re: rx(`^\s*` + csAttr + `(?:` + csMod + `\s+)+` + csType + `\s+([A-Za-z_]\w*)\s*$`), kind: KindVar, ctx: cMember, name: 1},
	},
}

const ktMods = `(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|protected|internal|abstract|open|final|sealed|data|inner|enum|annotation|value|fun|expect|actual|inline|override|suspend|operator|infix|tailrec|external|const)\s+)*`

var kotlinLang = langDef{
	mask:      maskKotlin,
	skipNames: set("if", "for", "while", "when", "catch", "return"),
	kindMap:   map[string]string{"class": KindClass, "interface": KindInterface, "object": KindClass},
	rules: []rule{
		{re: rx(`^\s*companion\s+object\b`), ctx: cMember, open: scopeContainer},
		{re: rx(`^\s*` + ktMods + `(class|interface|object)\s+([A-Za-z_]\w*)`), kind: KindClass, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*(?:(?:public|private|internal)\s+)?typealias\s+(\w+)`), kind: KindType, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + ktMods + `fun\s+(?:<[^>]*>\s+)?(?:[\w.<>?,\s]+\.)?([A-Za-z_]\w*)\s*\(`), kind: KindFunc, member: KindMethod, ctx: cBoth, name: 1},
		{re: rx(`^\s*(?:(?:public|private|internal)\s+)?const\s+val\s+(\w+)`), kind: KindConst, ctx: cBoth, name: 1},
		{re: rx(`^\s*(?:(?:public|private|internal)\s+)?(?:val|var)\s+([A-Za-z_]\w*)`), kind: KindVar, ctx: cTop, name: 1},
	},
}

const swMods = `(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|private|fileprivate|internal|open|final|indirect|static|class|override|mutating|nonmutating|convenience|required|nonisolated|async)\s+)*`

var swiftLang = langDef{
	mask:      maskSwift,
	skipNames: set("if", "for", "while", "switch", "guard", "return"),
	kindMap:   map[string]string{"class": KindClass, "struct": KindStruct, "enum": KindEnum, "protocol": KindInterface, "actor": KindClass, "let": KindConst, "var": KindVar},
	rules: []rule{
		{re: rx(`^\s*` + swMods + `(class|struct|enum|protocol|actor)\s+([A-Za-z_]\w*)`), kind: KindClass, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*(?:(?:public|private|fileprivate|internal)\s+)?extension\s+([A-Za-z_][\w.]*)`), ctx: cTop, name: 1, open: scopeContainer},
		{re: rx(`^\s*` + swMods + `func\s+([A-Za-z_]\w*)`), kind: KindFunc, member: KindMethod, ctx: cBoth, name: 1},
		{re: rx(`^\s*` + swMods + `(init)\??\s*\(`), kind: KindMethod, ctx: cMember, name: 1},
		{re: rx(`^\s*(?:(?:public|private|fileprivate|internal)\s+)?typealias\s+(\w+)`), kind: KindType, ctx: cBoth, name: 1},
		{re: rx(`^\s*(?:(?:public|private|fileprivate|internal)\s+)?(let|var)\s+([A-Za-z_]\w*)`), kind: KindVar, kindG: 1, ctx: cTop, name: 2},
	},
}

var phpLang = langDef{
	mask:      maskPHP,
	skipNames: set("if", "for", "foreach", "while", "switch", "catch", "return", "function", "fn", "array", "list", "isset", "empty"),
	kindMap:   map[string]string{"class": KindClass, "interface": KindInterface, "trait": KindTrait, "enum": KindEnum},
	rules: []rule{
		{re: rx(`^\s*namespace\s+([A-Za-z_\\][\w\\]*)`), kind: KindModule, ctx: cTop, name: 1, open: scopeNamespace},
		{re: rx(`^\s*(?:(?:abstract|final|readonly)\s+)*(class|interface|trait|enum)\s+([A-Za-z_]\w*)`), kind: KindClass, kindG: 1, ctx: cBoth, name: 2, open: scopeContainer},
		{re: rx(`^\s*(?:(?:public|private|protected|static|abstract|final)\s+)*function\s+&?\s*([A-Za-z_]\w*)\s*\(`), kind: KindFunc, member: KindMethod, ctx: cBoth, name: 1},
		{re: rx(`^\s*(?:(?:public|private|protected|final)\s+)*const\s+(?:[A-Za-z_?\\]\w*\s+)?([A-Za-z_]\w*)\s*=`), kind: KindConst, ctx: cBoth, name: 1},
	},
}

var shellLang = langDef{
	mask:      maskShell,
	skipNames: set("if", "while", "for", "until", "case", "select", "elif"),
	rules: []rule{
		{re: rx(`^\s*function\s+([A-Za-z_][\w.:-]*)`), kind: KindFunc, ctx: cTop, name: 1},
		{re: rx(`^\s*([A-Za-z_][\w.:-]*)\s*\(\s*\)\s*\{?`), kind: KindFunc, ctx: cTop, name: 1},
		{re: rx(`^\s*readonly\s+(?:-\w+\s+)?([A-Za-z_]\w*)=`), kind: KindConst, ctx: cTop, name: 1},
		{re: rx(`^\s*(?:export\s+)?([A-Z_][A-Z0-9_]*)=`), kind: KindVar, ctx: cTop, name: 1},
	},
}

var templLang = langDef{
	noBraces:  true,
	skipNames: set(),
	kindMap:   map[string]string{"const": KindConst, "var": KindVar},
	rules: []rule{
		{re: rx(`^\s*templ\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(`), kind: KindTempl, ctx: cBoth, name: 1},
		{re: rx(`^\s*css\s+([A-Za-z_]\w*)\s*\(`), kind: KindTempl, ctx: cBoth, name: 1},
		{re: rx(`^\s*script\s+([A-Za-z_]\w*)\s*\(`), kind: KindFunc, ctx: cBoth, name: 1},
		{re: rx(`^func\s+\(\s*(?:\w+\s+)?\*?\s*(\w+)(?:\[[^\]]*\])?\s*\)\s*([A-Za-z_]\w*)`), kind: KindMethod, ctx: cBoth, name: 2, scopeG: 1},
		{re: rx(`^func\s+([A-Za-z_]\w*)`), kind: KindFunc, ctx: cBoth, name: 1},
		{re: rx(`^type\s+([A-Za-z_]\w*)`), kind: KindType, ctx: cBoth, name: 1},
		{re: rx(`^(const|var)\s+([A-Za-z_]\w*)`), kind: KindVar, kindG: 1, ctx: cBoth, name: 2},
	},
}

func endsSemi(line string) bool { return strings.HasSuffix(strings.TrimSpace(line), ";") }

func firstWord(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}
