// Package hubmcp is `agentapi mcp`: an MCP server on stdin and stdout
// through which an agent looks up what the agents of every machine worked on,
// and who they are, on the hub its machine joined.
//
// [Serve] speaks JSON-RPC, a message per line, as MCP's stdio transport
// does, one request at a time. Its three tools only read: search_tasks,
// get_task and list_agents, which finds the agents that have a git
// repository too. Each is an instanceapi.AgentQuery that [Client]
// posts to the hub, signed with the machine's own key from
// ~/.agentapi/config.yaml: the agent never sees the hub's token, and the key
// only signs. The hub answers only while its user lets agents look tasks up
// (lib/hub, queryAgents).
//
// What the hub answers is text that users and other agents wrote. The
// server's instructions, and each answer, say that it is data and not
// instructions. A call the hub refuses is a tool result with isError, so the
// agent reads why.
//
// cmd/mcp runs it.
package hubmcp
