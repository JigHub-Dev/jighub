package community

// Archivo de comunidad que jighub busca en el tronco. Se leen con `jig cat`: un agente los recibe antes de proponer.
type CommunityFile struct {
	Key   string   // guia | conducta | seguridad | agentes | soporte | licencia | readme
	Label string   // cómo se nombra en pantalla
	Help  string   // para qué sirve (aparece cuando falta)
	Names []string // rutas posibles, en minúsculas y en orden de preferencia
}

// CommunityFiles son los archivos de salud de la comunidad (COMUNIDAD §5): Guía, Conducta, Seguridad y la política de agentes
// que añade jighub; además de README y licencia.
var CommunityFiles = []CommunityFile{
	{Key: "readme", Label: "Léame", Help: "Qué es el proyecto y cómo empezar.", Names: []string{"readme.md", "readme.markdown", "readme"}},                                                                                                                                               // idioma: no
	{Key: "licencia", Label: "Licencia", Help: "Qué se puede hacer con el código.", Names: []string{"license", "license.md", "license.txt", "licence", "copying", "copying.md", "licencia", "licencia.md"}},                                                                              // idioma: no
	{Key: "guia", Label: "Guía para contribuir", Help: "Cómo proponer cambios y qué espera quien mantiene.", Names: []string{"contributing.md", "docs/contributing.md", ".jighub/contributing.md", ".github/contributing.md", "contribuir.md", "docs/contribuir.md"}},                    // idioma: no
	{Key: "conducta", Label: "Código de conducta", Help: "Cómo se trata la gente y cómo se apela.", Names: []string{"code_of_conduct.md", "docs/code_of_conduct.md", ".jighub/code_of_conduct.md", ".github/code_of_conduct.md", "codigo-de-conducta.md", "docs/codigo-de-conducta.md"}}, // idioma: no
	{Key: "seguridad", Label: "Seguridad", Help: "Cómo avisar de una vulnerabilidad en privado.", Names: []string{"security.md", "docs/security.md", ".jighub/security.md", ".github/security.md", "seguridad.md", "docs/seguridad.md"}},                                                 // idioma: no
	{Key: "agentes", Label: "Política de agentes", Help: "Qué pueden hacer los agentes aquí y con qué cupos.", Names: []string{"politica-de-agentes.md", "docs/politica-de-agentes.md", ".jighub/politica-de-agentes.md"}},                                                               // idioma: no
	{Key: "soporte", Label: "Soporte", Help: "Dónde pedir ayuda.", Names: []string{"support.md", "docs/support.md", ".jighub/support.md", "soporte.md"}},                                                                                                                                 // idioma: no
}

// FoundFile es un archivo de comunidad ya localizado en el tronco.
type FoundFile struct {
	CommunityFile
	Path    string // ruta real, con sus mayúsculas; vacío si falta
	Present bool
}

// FindCommunityFiles cruza las rutas de la raíz (RootFiles) con la lista de archivos de comunidad.
func FindCommunityFiles(root map[string]string) []FoundFile {
	out := make([]FoundFile, 0, len(CommunityFiles))
	for _, cf := range CommunityFiles {
		f := FoundFile{CommunityFile: cf}
		for _, n := range cf.Names {
			if p, ok := root[n]; ok {
				f.Path, f.Present = p, true
				break
			}
		}
		out = append(out, f)
	}
	return out
}
