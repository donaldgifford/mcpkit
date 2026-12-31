// Package openapi reads the part of an OpenAPI 3.1 document that the
// generator binds tools to: one operation at a time, with its parameters,
// its successful responses and the schemas they reach.
//
// It is a reader, not a validator. It reports what it cannot represent
// (a remote reference, a reference that does not resolve, a keyword beside
// a reference) and records everything else faithfully, including the
// keywords it does not model, so that the caller decides what is
// supported. Only schemas reachable from a requested operation are read,
// so an unrelated part of a contract can use any feature it likes.
//
// Every value carries the line and column it was read from.
package openapi
