package vbase

// TemplateChoice es una plantilla que se puede elegir. Value es «organización/proyecto».
type TemplateChoice struct {
	Value, Description, Visibility string
	Checked                        bool
}

// FromTemplateVM es el formulario «Nuevo proyecto desde una plantilla».
type FromTemplateVM struct {
	Page
	Orgs      []OrgChoice
	Templates []TemplateChoice
	Val       map[string]string
	Vis       []VisOpt
	Error     string
	// CanCreateOrg: la cuenta puede crear organizaciones aquí.
	CanCreateOrg bool
}
