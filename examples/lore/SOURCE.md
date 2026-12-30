# Source of this fixture

Lore has no MCP endpoint yet. Its gateway is a design:
[DESIGN-0003](https://github.com/donaldgifford/lore/blob/217d5f2fde8f0abf6eaf50ab84777cda9bcf8164/docs/design/0003-mcp-gateway-agent-identity-policy-and-tools.md)
in `donaldgifford/lore`, read at commit
`217d5f2fde8f0abf6eaf50ab84777cda9bcf8164`.

This fixture takes from that design the two kinds of caller, the tool names
`lore_search`, `lore_list_inbox`, `lore_list_queue` and `lore_get_policy`, the
declared service agent with a scope and a ceiling of tools, and the reasons a
write is refused. Everything else here is synthetic: the threads, the people,
the agents and the proposals.

Nothing here calls Lore or GitHub, and Lore does not depend on this module.
