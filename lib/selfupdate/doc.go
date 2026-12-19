// Package selfupdate installs the latest release of Tendyard
// (k1dav-c/agentapi on GitHub) in place of the program that runs.
//
// [Source.Latest] looks the release up on GitHub's website, from where
// /releases/latest redirects, not its API: the API's limit for requests
// without a token (60 an hour per address) is reached at once by the
// machines of a fleet behind one address that update together. [Source.Install] takes the lock file
// next to the program ([Program.Lock]: .agentapi.lock, lib/filelock), so the
// instances that share the program replace it one at a time. Holding it, it
// downloads the binary for the platform ([PlatformAsset]) into the program's
// directory, checks it against the release's checksums.txt, checks that it
// runs and prints the release's version, asks [Source.Check] if set (a server
// checks that the binary would start with its settings), and renames it over
// the program, then syncs the directory. Unless forced, a program that is the
// release's version or newer by the time the lock is held stays: another
// instance installed it meanwhile.
//
// [Locate] resolves symlinks: an update replaces the file a symlink names, not
// the link. [Program.Blocked] says why the user can't replace the program
// (its directory isn't writable) and the one-time fix: copy it to
// ~/.local/bin and link the old path to the copy. [RetryTextBusy] retries a
// program just written while Linux reports ETXTBSY.
//
// Users: cmd/update (agentapi update), lib/httpapi (POST /update with
// --allow-update), cmd/hub (hub join says whether instances can update) and
// cmd/server (RetryTextBusy before a restart in place).
package selfupdate
