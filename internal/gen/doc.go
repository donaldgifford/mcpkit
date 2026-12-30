// Package gen is the generator behind the mcpkit command. It reads a
// binding file and the OpenAPI document it names, and renders a Go package
// that registers the selected operations as MCP tools.
//
// The steps are separate so that each command runs only what it needs:
//
//   - [LoadConfig] decodes and checks the binding file.
//   - [Load] also reads the contract and returns the [Model]: the selected
//     operations in the form the output is written from.
//   - [Render] turns a model into files, in memory.
//   - [Compare] compares rendered files with a directory, and [Write]
//     replaces them.
//
// Every file the generator opens is opened through an [os.Root] for the
// project root, so a path in a binding file cannot reach outside it, with
// or without a symbolic link.
//
// # What format 1 supports
//
// A tool binds one GET operation with no request body and exactly one
// successful JSON response whose schema is an object with declared
// properties. Path and query parameters become the tool's input, and must
// be strings, numbers, booleans or lists of those. References must point
// into the same document.
//
// In an output, a value the contract allows to be null or leaves out is
// held behind a pointer, so that an absent value is never confused with a
// zero. A choice between objects (oneOf, anyOf) becomes an open
// map[string]any that the host fills in, and a schema with no type becomes
// any. An untyped value that is optional is left out when it is null,
// because any cannot tell the two apart. Every other choice between
// schemas, allOf of more than one schema, recursive schemas and objects
// that mix declared and additional properties are rejected with the place
// they were found.
//
// The MCP SDK infers the schema a client is shown from the generated Go
// types, and that schema cannot carry a bound, a length, a pattern or an
// enum. The generated code enforces those on inputs itself and states them
// in each field's description. A constraint it would not enforce is
// rejected on an input instead of being dropped.
//
// # Generated files
//
// Each generated file carries a checksum of its own contents in its
// header. A file whose contents no longer match was changed after it was
// written, and [Write] refuses to replace it unless told to. That includes
// a change made by a formatter, so a formatter must leave generated files
// alone, as most do for a file marked "Code generated ... DO NOT EDIT.".
// The output is laid out so that gofmt and goimports change nothing.
//
// Runtime packages must never import this package or the command.
package gen
