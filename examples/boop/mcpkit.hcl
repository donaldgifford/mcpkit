# Bindings for two read-only Boop operations. The contract in
# api/openapi.yaml is a copy of boop's at the commit recorded in
# api/SOURCE.md. Every operation not selected here stays out of MCP.
mcpkit_version = "1"

bindings {
  package = "boopmcp"
  source  = "api/openapi.yaml"
  output  = "internal/boopmcp"
}

tool "list_findings" {
  operation_id = "listFindings"
  description  = "List security findings in visible repositories, most severe first."
  permission   = "findings.read"
  effect       = "read"
}

tool "get_repository_security" {
  operation_id = "getRepositorySecurity"
  description  = "Show one visible repository's open findings by fix bucket."
  permission   = "repositories.read"
  effect       = "read"
}
