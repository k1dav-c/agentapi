// Package gitdraft reads the changes in the agent's working directory and
// drafts a commit message or a pull request description from them with the
// agent's own CLI, run headless (`claude -p`, `codex exec`). It is the
// Explorer's Changes tab: lib/httpapi's gitAPI serves [ReadStatus] as GET
// /git/changes and a [Drafter] as POST /git/draft.
//
// # Drafts
//
// A [Drafter] writes one draft at a time ([ErrBusy] otherwise), for at most
// [DraftTimeout]. Its [Agent] is [Claude] (print mode, no session saved, no
// tools, MCP servers or hooks, on Sonnet), [Codex] (`codex exec
// --ephemeral` in its read-only sandbox) or [Demo] (a canned draft);
// cmd/server picks it for the agent type (gitDraftAgent). The CLI gets the
// prompt on stdin and procenv.ForAgent's environment, without Tendyard's
// secrets. The patch is made from copies of both sides (at most 300 files,
// 1 MiB a side and 32 MiB in all), then cut to [DiffBudget] bytes shared
// fairly across the files on line boundaries ([TruncateDiff]), so one large
// generated file can't crowd out the rest.
//
// # Git runs no program the repository configures
//
// The agent can write the repository's .git/config and .gitattributes, so a
// git command that reads the working tree could run what they name: a clean
// or smudge filter (also on a "racily clean" file git hashes again), a
// textconv or external diff driver, an fsmonitor hook, a lazy fetch of a
// partial clone through a configured transport, or gpg for a signature git
// log shows. Here git only reads the repository's objects, refs and index:
// rev-parse, symbolic-ref, merge-base, ls-tree, ls-files, cat-file without
// --filters, and log without signatures or patches. Tendyard compares the
// working tree with the index itself (the index's stat data, else a hash
// of the file's bytes), and diffs copies of both sides in a temporary
// directory outside the repository with `git diff --no-index` and none of
// the user's configuration. The overrides on each command (gitArgs, gitEnv)
// turn off what could still run: fsmonitor, signatures, lazy fetches and
// every transport. The cost is that a file a filter changes (Git LFS, line
// endings) shows as modified when its stat data changed.
package gitdraft
