// Package accounts keeps the subscription accounts Claude Code and Codex
// can run on, one directory each: <root>/<agent>/<name>
// (~/.agentapi/accounts/<agent>/<name>, [Root]) is the account's
// CLAUDE_CONFIG_DIR or CODEX_HOME. The agent's own directory (~/.claude,
// ~/.codex, or the variable's value) is the account named [Default].
// Switching accounts is starting the agent with another value.
//
// # Sharing
//
// [Store.Link] makes each shared entry of the account a symlink to the
// default directory's: the session logs and history, created in the default
// directory first if missing, so a session started on one account resumes on
// another and lib/sessions reads every account's logs in one place; and what
// the user set up (settings, instructions, skills, commands, ...) when the
// default has it. An entry the account has of its own is kept: a non-empty
// directory, a file, or a link elsewhere. An agent that saves a shared file
// with a rename replaces the link with a file of its own, which diverges from
// then on. Credentials (.credentials.json, .claude.json, auth.json) and
// runtime state are never shared. Claude Code's .claude.json names the
// signed-in account, so a new account gets the MCP servers, a few choices and
// each project's trust and allowed tools from the default's once, through
// lib/atomicfile. [Shared] sorts what Link did.
//
// # Entry points
//
// [Store.Add] makes or completes an account (agentapi account add).
// [Store.Create] makes only a new one for POST /accounts: [CheckName] limits
// the name to one path element ([ErrInvalidName]), and os.Mkdir refuses
// anything already at the path, a link included ([ErrExists]), so two creates
// of one name can't both succeed; without a name it picks one, and [Title]
// calls the account by its login. [Store.List] lists default first, then the
// others by name, with whether each is signed in and, from its files, who as
// ([Account].Identity: the ID token's claims in Codex's auth.json, the account
// noted in .claude.json; the same ID as the running agent reports). [Store.Env] links again and
// returns the variables that start the agent on an account; Codex's accounts
// also get CODEX_SQLITE_HOME, the default directory unless one is set, so
// they share the thread databases. [Store.LoginCommand] is the command the
// user runs to sign one in; Tendyard never runs it. [Next] is the next
// signed-in, unlimited account in List's order, for --account-auto-switch.
//
// Users: cmd/account (agentapi account add|list|remove), cmd/server (the
// accountSource it gives Claude Code and Codex servers), lib/native
// (account.go: the account each launch runs on, switches, limits) and
// lib/httpapi (POST /accounts).
package accounts
