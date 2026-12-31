package gen

// Model is the normalized form of a binding file and the operations it
// selects. Everything in it is sorted, so rendering it twice gives the
// same bytes.
type Model struct {
	// Package is the generated package name.
	Package string
	// ConfigFile and SourceFile are the binding file and the contract,
	// relative to the project root. Contract names the contract by its
	// title and version.
	ConfigFile string
	SourceFile string
	Contract   string
	// Tools are sorted by tool name.
	Tools []*ToolModel
	// Structs and Enums are the named types the tools' inputs and
	// outputs reach, sorted by Go name.
	Structs []*Struct
	Enums   []*Enum
	// Permissions are the distinct permissions of the tools, sorted.
	Permissions []string
}

// ToolModel is one tool bound to one operation.
type ToolModel struct {
	Name        string
	Description string
	Permission  string
	// OperationID, HTTPMethod and Path say which operation the tool is
	// bound to. They appear in comments only.
	OperationID string
	HTTPMethod  string
	Path        string
	// Method is the name of the Service method.
	Method string
	Input  *Struct
	// Output is the result type and OutputName the name the tool gives
	// it. When the response is a component schema, the struct is the
	// component's, listed in Model.Structs, and OutputName is an alias
	// for it: two tools that return the same schema then return the same
	// Go type. Otherwise the struct is the tool's own and has that name.
	Output       *Struct
	OutputName   string
	OutputShared bool
}

// Struct is a generated struct type.
type Struct struct {
	Name string
	// Doc is the sentence that opens the type's comment and Description
	// what the contract says about it.
	Doc         string
	Description string
	// Fields are sorted by JSON name.
	Fields []*Field
}

// Validated reports whether any field has a check.
func (s *Struct) Validated() bool {
	for _, f := range s.Fields {
		if len(f.Checks) > 0 {
			return true
		}
	}

	return false
}

// Field is one struct field.
type Field struct {
	Name string
	JSON string
	// Doc is the description a model reads in the schema.
	Doc string
	// Type is the Go type as written, with its pointer if it has one.
	Type string
	// Pointer is set when Type is a pointer to the value type.
	Pointer bool
	// Slice is set when the value is a slice.
	Slice bool
	// Omit is the JSON option that leaves an absent value out: empty for
	// a required field.
	Omit string
	// Checks are the constraints the generated code enforces on an
	// input.
	Checks []Check
}

// Check is one constraint on an input field.
type Check struct {
	// Failed is a Go expression that is true when the value breaks the
	// constraint. The value is written as %s.
	Failed string
	// Message completes "<name> must ...".
	Message string
	// Each is set when the constraint applies to every element of a
	// slice.
	Each bool
	// Pattern is the regular expression a pattern check compiles, and
	// PatternVar the variable that holds it.
	Pattern    string
	PatternVar string
}

// Enum is a generated string type with a fixed set of values.
type Enum struct {
	Name        string
	Doc         string
	Description string
	// Values are in contract order.
	Values []string
	// Constants are the Go constant names beside Values. It is empty
	// when the values do not all make distinct Go names.
	Constants []string
	// Validated is set when an input uses the type, which needs its
	// valid method.
	Validated bool
}
