# Bindings for two read-only Repo Guardian operations. The contract in
# api/openapi.yaml is a copy of repo-guardian's at the commit recorded in
# api/SOURCE.md. Every operation not selected here stays out of MCP.
mcpkit_version = "1"

bindings {
  package = "guardianmcp"
  source  = "api/openapi.yaml"
  output  = "internal/guardianmcp"
}

tool "get_compliance_summary" {
  operation_id = "getSummary"
  description  = "Summarize compliance across visible repositories."
  permission   = "compliance.read"
  effect       = "read"
}

tool "list_repository_controls" {
  operation_id = "listRepositoryControls"
  description  = "List controls for one visible repository."
  permission   = "repositories.read"
  effect       = "read"
}
