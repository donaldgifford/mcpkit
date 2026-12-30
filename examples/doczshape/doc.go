// Package doczshape is a host shaped like Docz, mounted two ways: with the
// MCP SDK directly, as Docz does today, and with mcpkit. It exists so the
// two can be sent the same requests and their answers compared before a
// real migration is reviewed.
//
// # What this is not
//
// The SDK-direct handler is a reconstruction of Docz at commit cb2642d,
// written from reading its source. It is not Docz and it was never
// compared with a running Docz. Agreement between the two handlers here
// shows that mcpkit can serve the same contract the reconstruction serves.
// It does not show that the reconstruction matches Docz. INV-0003 lists
// what was and was not compared.
//
// Three things are shared by both handlers on purpose, because a migration
// would keep them: the store with its visibility rules, the code that
// builds each tool's output and text, and the token verifier. What differs,
// and so what the comparison measures, is everything between the HTTP
// request and those: the bearer gate, the rate limiter's place in the
// chain, the catalog a client lists, cache hints and how errors are
// reported.
//
// The data is synthetic. The store's shapes are simplified where Docz's
// nested types were not traced.
//
// # Mounting
//
// [NewHost] takes the handler as a startup choice. [ModeLegacy] serves the
// reconstruction, [ModeMCPKit] serves mcpkit behind the host's own token
// verifier, and [ModeOff] leaves /mcp unrouted. Rolling back is starting
// with the previous mode: nothing is migrated in the store or the tokens.
package doczshape
