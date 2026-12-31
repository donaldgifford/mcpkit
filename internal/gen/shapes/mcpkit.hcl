# Bindings for the synthetic Shapes contract. The tools are declared out of
# name order on purpose: the output is sorted, so the order here must not
# matter.
mcpkit_version = "1"

bindings {
  package = "shapesmcp"
  source  = "openapi.yaml"
  output  = "shapesmcp"
}

tool "list_widgets" {
  operation_id = "listWidgets"
  description  = "List an organization's widgets."
  permission   = "widgets.read"
  effect       = "read"
}

tool "get_widget" {
  operation_id = "getWidget"
  description  = "Get one widget by its id."
  permission   = "widgets.read"
  effect       = "read"
}
