# Source of these models

`models.gen.go` is an excerpt of
[`internal/api/gen/api.gen.go`](https://github.com/donaldgifford/boop/blob/0bee40ea778b052554d0a2c532ad307e4779451b/internal/api/gen/api.gen.go)
from `donaldgifford/boop` at commit `0bee40ea778b052554d0a2c532ad307e4779451b`,
the same commit as the contract in `../../api`. Boop generates that file with
oapi-codegen v2.8.0.

The excerpt is these type declarations with their comments, unchanged: `Cursor`,
`EffectCounts`, `Finding`, `FindingBucket`, `FindingKind`, `FindingList`,
`FindingSource`, `FindingState`, `FixState`, `FixedBy`, `Limit`,
`ListFindingsParams`, `NextCursor`, `Owner`, `Purl`, `Repo`, `RepositoryID`,
`RepositorySecurity`, `SecurityBucket` and `Severity`. They are what the
operations `listFindings` and `getRepositorySecurity` take and return. The
package comment and the import block are the only lines written here. Nothing
else of the file is copied: no server, client or embedded specification.

It is a fixture. It stands in for the generated models a host already has, so
that the example can show a host keeping them and the tests can compare them
with the bindings mcpkit generates. Boop is not a dependency of this module.
