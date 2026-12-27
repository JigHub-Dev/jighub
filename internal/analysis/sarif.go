package analysis

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/claves"
)

// Lectura de SARIF 2.1.0 en flujo: el documento no se carga entero en memoria; de cada resultado y cada regla se guarda solo lo
// recortado. Lo que pasa de los topes se cuenta como omitido, salvo el tamaño, el anidado y las ejecuciones, que rechazan.

// Result es un resultado listo para guardar; las etiquetas son las columnas de InsertAnalysisFindings.
type Result struct {
	Rank        int16  `json:"rank"`
	Fingerprint string `json:"fingerprint"`
	RuleID      string `json:"rule_id"`
	RuleName    string `json:"rule_name"`
	Help        string `json:"help"`
	HelpURL     string `json:"help_url"`
	Level       string `json:"level"`
	Severity    string `json:"severity"`
	Security    bool   `json:"security"`
	Path        string `json:"path"`
	Line        int32  `json:"line"`
	EndLine     int32  `json:"end_line"`
	Message     string `json:"message"`
}

// size es lo que ocupa guardado.
func (r Result) size() int64 {
	return int64(len(r.Fingerprint)+len(r.RuleID)+len(r.RuleName)+len(r.Help)+len(r.HelpURL)+len(r.Path)+len(r.Message)) + rowBytes
}

// Tool es lo que dijo una herramienta.
type Tool struct {
	Name     string
	Results  []Result
	Omitted  int // pasaron del tope
	Unplaced int // traían una ruta que no es del proyecto
}

// limited corta en MaxRaw.
type limited struct {
	r io.Reader
	n int64
}

func (l *limited) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	if l.n += int64(n); l.n > MaxRaw {
		return 0, ErrTooBig
	}
	return n, err
}

// guard además mira el JSON según pasa: el anidado y el largo de cada cadena, antes de que el decodificador los junte.
type guard struct {
	limited
	depth, str      int
	inString, after bool // after: el byte anterior de la cadena era una barra invertida
}

func (g *guard) Read(p []byte) (int, error) {
	n, err := g.limited.Read(p)
	for _, c := range p[:n] {
		if g.inString {
			switch {
			case g.after:
				g.after = false
			case c == '\\':
				g.after = true
			case c == '"':
				g.inString = false
			}
			if g.str++; g.str > MaxString {
				return 0, ErrTooBig
			}
			continue
		}
		switch c {
		case '"':
			g.inString, g.str = true, 0
		case '{', '[':
			if g.depth++; g.depth > MaxDepth {
				return 0, ErrTooBig
			}
		case '}', ']':
			g.depth--
		}
	}
	return n, err
}

type sarifText struct {
	Text      string   `json:"text"`
	ID        string   `json:"id"`
	Arguments []string `json:"arguments"`
}

type sarifProps struct {
	Tags             json.RawMessage `json:"tags"`
	SecuritySeverity json.RawMessage `json:"security-severity"`
}

type sarifRule struct {
	ID                   string               `json:"id"`
	Name                 string               `json:"name"`
	ShortDescription     sarifText            `json:"shortDescription"`
	FullDescription      sarifText            `json:"fullDescription"`
	Help                 sarifText            `json:"help"`
	HelpURI              string               `json:"helpUri"`
	MessageStrings       map[string]sarifText `json:"messageStrings"`
	DefaultConfiguration struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
	Properties sarifProps `json:"properties"`
}

// rule es lo que se guarda de una regla.
type rule struct {
	id, name, short, help, url, level string
	messages                          map[string]string
	security                          bool
	severity                          float64
}

type component struct{ rules []rule }

type sarifLocation struct {
	URI   string `json:"uri"`
	Index *int   `json:"index"`
}

type sarifResult struct {
	RuleID    string `json:"ruleId"`
	RuleIndex *int   `json:"ruleIndex"`
	Rule      struct {
		ID            string `json:"id"`
		Index         *int   `json:"index"`
		ToolComponent struct {
			Index *int `json:"index"`
		} `json:"toolComponent"`
	} `json:"rule"`
	Kind          string    `json:"kind"`
	Level         string    `json:"level"`
	BaselineState string    `json:"baselineState"`
	Message       sarifText `json:"message"`
	Locations     []struct {
		PhysicalLocation struct {
			ArtifactLocation sarifLocation `json:"artifactLocation"`
			Region           struct {
				StartLine int `json:"startLine"`
				EndLine   int `json:"endLine"`
			} `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
	Suppressions []struct {
		Status string `json:"status"`
	} `json:"suppressions"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Fingerprints        map[string]string `json:"fingerprints"`
	Properties          sarifProps        `json:"properties"`
}

// raw es un resultado a medio leer: sus reglas y archivos pueden venir después.
type raw struct {
	ruleID, level, message, messageID, uri, partial string
	args                                            []string
	ruleIndex, extension, artifact                  int // -1: no viene
	line, endLine                                   int
	security                                        bool
	severity                                        float64
}

const (
	maxArtifacts  = 100_000
	maxExtensions = 100
	maxURI        = 4000 // antes de quitarle lo que sobra
	// maxValues son los elementos que puede traer lo que se decodifica de una vez (un resultado, una regla): en 32 MiB caben
	// millones de «{}», y cada uno ocupa en memoria muchas veces lo que en el informe.
	maxValues = 500_000
)

// decode lee el siguiente valor, si no trae más de maxValues elementos.
func (p *sarifParser) decode(v any) error {
	if err := p.dec.Decode(&p.buf); err != nil {
		return err
	}
	values, quoted := 0, false
	for i := 0; i < len(p.buf); i++ {
		switch c := p.buf[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && c == ',':
			if values++; values > maxValues {
				return ErrTooBig
			}
		}
	}
	return json.Unmarshal(p.buf, v)
}

// ParseSARIF lee un SARIF 2.1.0. strip es el principio de las rutas que sobra.
func ParseSARIF(r io.Reader, strip string) (out []Tool, err error) {
	defer ajeno.Red("sarif", func(error) { out, err = nil, badReport("no se pudo analizar el informe") }) // idioma: no
	return parseSARIFHere(r, strip)
}

func parseSARIFHere(r io.Reader, strip string) ([]Tool, error) {
	dec := json.NewDecoder(&guard{limited: limited{r: r}})
	p := &sarifParser{dec: dec, strip: strip, byName: map[string]*Tool{}, seen: map[string]int{}}
	version := ""
	err := p.object(func(key string) error {
		switch key {
		case "version":
			return dec.Decode(&version)
		case "runs":
			return p.array(p.run)
		}
		return p.skip()
	})
	if err != nil {
		return nil, readErr(err)
	}
	if version != "2.1.0" {
		return nil, badReport("solo se lee SARIF 2.1.0 («version»: \"2.1.0\")") // idioma: no
	}
	if len(p.byName) == 0 {
		return nil, badReport("el SARIF no trae ningún «run»") // idioma: no
	}
	out := make([]Tool, 0, len(p.byName))
	for _, name := range slices.Sorted(maps.Keys(p.byName)) {
		out = append(out, *p.byName[name])
	}
	return out, nil
}

// readErr convierte lo que falla al leer en un mensaje para quien envió.
func readErr(err error) error {
	var fe *FormatError
	if errors.Is(err, ErrTooBig) || errors.As(err, &fe) {
		return err
	}
	return badReport("el informe no se pudo leer: ¿está completo y en el formato que dices?") // idioma: no
}

type sarifParser struct {
	dec    *json.Decoder
	strip  string
	runs   int
	total  int // resultados guardados, entre todas las ejecuciones
	byName map[string]*Tool
	seen   map[string]int // cuántas veces salió cada resultado idéntico
	buf    json.RawMessage
}

func (p *sarifParser) delim(want json.Delim) error {
	t, err := p.dec.Token()
	if err != nil {
		return err
	}
	if t != want {
		return badReport("el SARIF no tiene la forma esperada") // idioma: no
	}
	return nil
}

func (p *sarifParser) object(field func(key string) error) error {
	if err := p.delim('{'); err != nil {
		return err
	}
	for p.dec.More() {
		t, err := p.dec.Token()
		if err != nil {
			return err
		}
		key, ok := t.(string)
		if !ok {
			return badReport("el SARIF no tiene la forma esperada") // idioma: no
		}
		if err := field(key); err != nil {
			return err
		}
	}
	_, err := p.dec.Token()
	return err
}

func (p *sarifParser) array(item func() error) error {
	if err := p.delim('['); err != nil {
		return err
	}
	for p.dec.More() {
		if err := item(); err != nil {
			return err
		}
	}
	_, err := p.dec.Token()
	return err
}

// skip pasa por encima de un valor sin guardarlo.
func (p *sarifParser) skip() error {
	depth := 0
	for {
		t, err := p.dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
		if depth == 0 {
			return nil
		}
	}
}

func (p *sarifParser) rules(c *component) error {
	return p.array(func() error {
		var r sarifRule
		if err := p.decode(&r); err != nil {
			return err
		}
		if len(c.rules) >= MaxRules { // las que sobran no se guardan: sus resultados salen sin ayuda
			return nil
		}
		out := rule{id: line(r.ID, MaxRule), name: line(r.Name, MaxRule), short: line(r.ShortDescription.Text, MaxMessage),
			url: link(r.HelpURI), level: r.DefaultConfiguration.Level}
		for _, text := range []string{r.Help.Text, r.FullDescription.Text, r.ShortDescription.Text} {
			if out.help = block(text, MaxHelp); out.help != "" {
				break
			}
		}
		out.security, out.severity = securityOf(r.Properties)
		for _, k := range slices.Sorted(maps.Keys(r.MessageStrings)) {
			if len(out.messages) >= 20 {
				break
			}
			if out.messages == nil {
				out.messages = map[string]string{}
			}
			out.messages[line(k, MaxRule)] = block(r.MessageStrings[k].Text, MaxMessage)
		}
		c.rules = append(c.rules, out)
		return nil
	})
}

func (p *sarifParser) component(c *component, name *string) error {
	return p.object(func(key string) error {
		switch key {
		case "name":
			var s string
			if err := p.dec.Decode(&s); err != nil {
				return err
			}
			if name != nil {
				*name = line(s, MaxName)
			}
			return nil
		case "rules":
			return p.rules(c)
		}
		return p.skip()
	})
}

func (p *sarifParser) run() error {
	if p.runs++; p.runs > MaxRuns {
		return ErrTooBig
	}
	var (
		name       string
		driver     component
		extensions []component
		artifacts  []string
		results    []raw
		omitted    int
		listed     bool
	)
	err := p.object(func(key string) error {
		switch key {
		case "tool":
			return p.object(func(key string) error {
				switch key {
				case "driver":
					return p.component(&driver, &name)
				case "extensions":
					return p.array(func() error {
						if len(extensions) >= maxExtensions {
							return p.skip()
						}
						extensions = append(extensions, component{})
						return p.component(&extensions[len(extensions)-1], nil)
					})
				}
				return p.skip()
			})
		case "artifacts":
			return p.array(func() error {
				var a struct {
					Location sarifLocation `json:"location"`
				}
				if err := p.decode(&a); err != nil {
					return err
				}
				if len(artifacts) < maxArtifacts {
					artifacts = append(artifacts, clip(a.Location.URI, maxURI, false))
				}
				return nil
			})
		case "results":
			listed = true
			return p.array(func() error {
				var r sarifResult
				if err := p.decode(&r); err != nil {
					return err
				}
				if skipped(r) {
					return nil
				}
				if p.total >= MaxResults {
					omitted++
					return nil
				}
				p.total++
				results = append(results, reduce(r))
				return nil
			})
		}
		return p.skip()
	})
	if err != nil {
		return err
	}
	if name == "" {
		return badReport("cada «run» necesita tool.driver.name") // idioma: no
	}
	// Sin «results» la herramienta no llegó a mirar: tomarlo por «no hay nada» daría por arreglado lo anterior.
	if !listed {
		return badReport("un «run» no trae «results» (una lista vacía si no encontró nada)") // idioma: no
	}
	t := p.byName[name]
	if t == nil {
		t = &Tool{Name: name}
		p.byName[name] = t
	}
	t.Omitted += omitted
	// Cada regla por su identificador, la primera que salga: buscarla en la lista por cada resultado son miles de millones de
	// comparaciones con las extensiones llenas.
	byID := map[string]*rule{}
	index := func(rules []rule) {
		for i := range rules {
			if _, ok := byID[rules[i].id]; !ok {
				byID[rules[i].id] = &rules[i]
			}
		}
	}
	index(driver.rules)
	for _, c := range extensions {
		index(c.rules)
	}
	for _, r := range results {
		out, unplaced := p.resolve(name, r, driver, extensions, byID, artifacts)
		if unplaced {
			t.Unplaced++
		}
		t.Results = append(t.Results, out)
	}
	return nil
}

// skipped son los resultados que no son un hallazgo abierto: los que pasaron, los silenciados en el código y los que ya no están.
func skipped(r sarifResult) bool {
	if r.Kind == "pass" || r.Kind == "notApplicable" || r.BaselineState == "absent" {
		return true
	}
	for _, s := range r.Suppressions {
		if s.Status == "" || s.Status == "accepted" {
			return true
		}
	}
	return false
}

func orNone(i *int) int {
	if i == nil || *i < 0 {
		return -1
	}
	return *i
}

func reduce(r sarifResult) raw {
	out := raw{ruleID: line(r.RuleID, MaxRule), level: r.Level, message: block(r.Message.Text, MaxMessage),
		messageID: line(r.Message.ID, MaxRule), ruleIndex: orNone(r.RuleIndex), extension: orNone(r.Rule.ToolComponent.Index), artifact: -1}
	if out.ruleID == "" {
		out.ruleID = line(r.Rule.ID, MaxRule)
	}
	if out.ruleIndex < 0 {
		out.ruleIndex = orNone(r.Rule.Index)
	}
	if out.message == "" {
		for _, a := range r.Message.Arguments {
			if len(out.args) >= 10 {
				break
			}
			out.args = append(out.args, line(a, MaxRule))
		}
	}
	if len(r.Locations) > 0 {
		at := r.Locations[0].PhysicalLocation
		out.uri = clip(at.ArtifactLocation.URI, maxURI, false)
		out.artifact = orNone(at.ArtifactLocation.Index)
		out.line, out.endLine = at.Region.StartLine, at.Region.EndLine
	}
	prints := r.PartialFingerprints
	if len(prints) == 0 {
		prints = r.Fingerprints
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(prints)) {
		if b.Len() > MaxMessage {
			break
		}
		b.WriteString(line(k, MaxRule) + "=" + line(prints[k], MaxRule) + ";")
	}
	out.partial = b.String()
	out.security, out.severity = securityOf(r.Properties)
	return out
}

func securityOf(p sarifProps) (bool, float64) {
	var tags []string
	_ = json.Unmarshal(p.Tags, &tags) // otra forma: sin etiquetas
	security := slices.ContainsFunc(tags, func(t string) bool { return strings.EqualFold(t, "security") })
	score, err := strconv.ParseFloat(strings.Trim(string(p.SecuritySeverity), `"`), 64)
	if err != nil || !(score > 0 && score <= 10) {
		return security, 0
	}
	return true, score
}

func severityOf(score float64) (string, int16) {
	switch {
	case score >= 9:
		return "critical", 0
	case score >= 7:
		return "high", 1
	case score >= 4:
		return "medium", 2
	case score > 0:
		return "low", 3
	}
	return "", -1
}

var levelRank = map[string]int16{"error": 1, "warning": 2, "note": 3, "none": 4}

// fill pone los argumentos en los huecos «{0}», «{1}»… de una sola pasada: lo que trae un argumento no se vuelve a mirar, o
// unos argumentos que nombran al siguiente multiplican el mensaje hasta agotar la memoria.
func fill(message string, args []string) string {
	pairs := make([]string, 0, 2*len(args))
	for i, a := range args {
		pairs = append(pairs, "{"+strconv.Itoa(i)+"}", a)
	}
	return strings.NewReplacer(pairs...).Replace(message)
}

func (p *sarifParser) resolve(tool string, r raw, driver component, extensions []component, byID map[string]*rule, artifacts []string) (Result, bool) {
	found := rule{}
	comp := driver
	if r.extension >= 0 && r.extension < len(extensions) {
		comp = extensions[r.extension]
	}
	if r.ruleIndex >= 0 && r.ruleIndex < len(comp.rules) && (r.ruleID == "" || comp.rules[r.ruleIndex].id == r.ruleID) {
		found = comp.rules[r.ruleIndex]
	} else if x := byID[r.ruleID]; x != nil && r.ruleID != "" {
		found = *x
	}
	out := Result{RuleID: r.ruleID, RuleName: found.name, Help: found.help, HelpURL: found.url, Message: r.message}
	if out.RuleID == "" {
		out.RuleID = found.id
	}
	if out.Message == "" {
		out.Message = block(fill(found.messages[r.messageID], r.args), MaxMessage)
	}
	for _, text := range []string{found.short, out.RuleID, "(sin mensaje)"} { // idioma: no
		if out.Message == "" {
			out.Message = text
		}
	}
	for _, level := range []string{r.level, found.level, "warning"} {
		if _, ok := levelRank[level]; ok {
			out.Level = level
			break
		}
	}
	score := r.severity
	if score == 0 {
		score = found.severity
	}
	out.Security = r.security || found.security
	out.Severity, out.Rank = severityOf(score)
	if out.Rank < 0 {
		out.Rank = levelRank[out.Level]
	}

	uri := r.uri
	if uri == "" && r.artifact >= 0 && r.artifact < len(artifacts) {
		uri = artifacts[r.artifact]
	}
	unplaced := false
	if uri != "" {
		out.Path = cleanPath(uri, p.strip, true)
		unplaced = out.Path == ""
	}
	if out.Path != "" && r.line >= 1 && r.line <= MaxLine {
		out.Line, out.EndLine = int32(r.line), int32(r.line)
		if r.endLine > r.line && r.endLine <= MaxLine {
			out.EndLine = int32(r.endLine)
		}
	}

	// La huella no usa la línea: un descarte sigue valiendo cuando el código se mueve. Sin la huella de la herramienta, dos
	// iguales en el mismo archivo se distinguen por su orden.
	key := strings.Join([]string{tool, out.RuleID, out.Path, out.Message}, "\x00")
	extra := r.partial
	if extra == "" {
		sum := sha256.Sum256([]byte(key))
		n := p.seen[string(sum[:])]
		p.seen[string(sum[:])] = n + 1
		extra = "#" + strconv.Itoa(n)
	}
	sum := sha256.Sum256([]byte(key + "\x00" + extra))
	out.Fingerprint = hex.EncodeToString(sum[:])
	// La huella va con el texto tal cual; lo que se guarda y se enseña, con las claves tapadas: un escáner de secretos las
	// cita en el mensaje, y de ahí saldrían a la web, la API, MCP y jh.
	out.Message, out.Help = sinClaves(out.Message), sinClaves(out.Help)
	return out, unplaced
}

// sinClaves tapa en un texto de un informe lo que las reglas reconocen como clave; con más de las que se miran, todo.
func sinClaves(s string) string {
	if masked, ok := claves.RedactFile(s); ok {
		return masked
	}
	return claves.Mask
}
