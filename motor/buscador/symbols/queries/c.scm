(struct_specifier name: (type_identifier) @name) @definition.struct
(union_specifier name: (type_identifier) @name) @definition.struct
(enum_specifier name: (type_identifier) @name) @definition.enum
(type_definition declarator: (type_identifier) @name) @definition.type
(type_definition declarator: (pointer_declarator declarator: (type_identifier) @name)) @definition.type
(type_definition declarator: (function_declarator declarator: (parenthesized_declarator (pointer_declarator declarator: (type_identifier) @name)))) @definition.type
(preproc_def name: (identifier) @name) @definition.macro
(preproc_function_def name: (identifier) @name) @definition.macro
(enumerator name: (identifier) @name) @definition.constant
(field_declaration declarator: (field_identifier) @name) @definition.field
(field_declaration declarator: (pointer_declarator declarator: (field_identifier) @name)) @definition.field
(field_declaration declarator: (array_declarator declarator: (field_identifier) @name)) @definition.field
; `MACRO(args)` followed by a body at file level, as in `SYSCALL_DEFINE3(read, …) {`.
(translation_unit
  (expression_statement (call_expression function: (identifier) @name arguments: (argument_list . (_) @arg))) @definition.function
  . (compound_statement) @end)
(preproc_ifdef
  (expression_statement (call_expression function: (identifier) @name arguments: (argument_list . (_) @arg))) @definition.function
  . (compound_statement) @end)
