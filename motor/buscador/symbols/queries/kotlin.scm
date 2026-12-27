(class_declaration (type_identifier) @name) @definition.class
(class_declaration "interface" (type_identifier) @name) @definition.interface
(class_declaration "enum" (type_identifier) @name) @definition.enum
(object_declaration (type_identifier) @name) @definition.class
(companion_object (type_identifier) @name) @definition.class
(type_alias (type_identifier) @name) @definition.type
(enum_entry (simple_identifier) @name) @definition.constant
(function_declaration (simple_identifier) @name) @definition.function
(class_body (function_declaration (simple_identifier) @name) @definition.method)
(enum_class_body (function_declaration (simple_identifier) @name) @definition.method)
(secondary_constructor "constructor" @name) @definition.method
; Properties only at file or class level, so that locals stay out.
(source_file (property_declaration (variable_declaration (simple_identifier) @name)) @definition.constant)
((source_file
  (property_declaration (binding_pattern_kind) @keyword (variable_declaration (simple_identifier) @name)) @definition.variable)
  (#eq? @keyword "var"))
(class_body (property_declaration (variable_declaration (simple_identifier) @name)) @definition.field)
(enum_class_body (property_declaration (variable_declaration (simple_identifier) @name)) @definition.field)
(class_parameter (binding_pattern_kind) . (simple_identifier) @name) @definition.field
