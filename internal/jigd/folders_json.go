package jigd

import "encoding/json"

// UnmarshalJSON completa `folders` en un proyecto sin verificador, donde jig no manda `trunk` (la salud): de ella solo hay la punta.
func (f *Folders) UnmarshalJSON(b []byte) error {
	type plain Folders
	v := struct {
		*plain
		Trunk *Trunk `json:"trunk"`
	}{plain: (*plain)(f)}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if v.Trunk == nil {
		f.Trunk = Trunk{Tip: f.Tip}
	} else {
		f.Trunk = *v.Trunk
	}
	return nil
}
