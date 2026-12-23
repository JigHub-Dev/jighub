package vistazo

import (
	"strings"

	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// ByFolder reparte lo que dicen los agentes entre las carpetas ocupadas, por el nombre con que trabajan: said es lo de cada
// carpeta y loose, lo de quien no tiene ninguna. Con dos cuentas bajo el mismo nombre vale lo más reciente.
func ByFolder(folders []jigd.Folder, list []issues.AgentLine) (said map[string]issues.AgentLine, loose []issues.AgentLine) {
	said = map[string]issues.AgentLine{}
	for _, x := range list {
		placed := false
		for _, f := range folders {
			if f.State != "busy" || f.Agent == nil || !strings.EqualFold(*f.Agent, x.Agent) {
				continue
			}
			placed = true
			if old, has := said[f.Folder]; !has || x.At.After(old.At) {
				said[f.Folder] = x
			}
		}
		if !placed {
			loose = append(loose, x)
		}
	}
	return said, loose
}
