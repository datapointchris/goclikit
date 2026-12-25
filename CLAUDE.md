# goclikit — Claude Code instructions

A public Go library, not a CLI. There is no `main` package and nothing to
install. It ships as git tags, and any cobra CLI whose `go.mod` requires it is
a consumer.

This one is written to be used by strangers. Treat the exported API, the README
and the godoc as the product — a change that is merely convenient for the
internal consumers is not automatically right. § Releasing gives the command
that lists them.

## Layout

The root package is one flat directory. `doc.go` says what a consumer's `main`
gets. This lists every exported function, type, constant and variable beside
its file, the subpackage's included:

```bash
rg '^(func|type|const|var) [A-Z]' --glob '*.go' --glob '!*_test.go'
```

`timewindow/` is the one subpackage. It parses `--since` and `--until`, and
imports only the standard library. **When command files call a helper, put the
helper in a subpackage that imports nothing from the root.** The command file
then calls it without importing the root package, so the constraint below still
holds. A consumer's non-CLI packages can call it too, and take no cobra with it.

## The constraint every feature is designed against

**A consuming CLI imports this package in exactly one file.** `main` names it
in one `AddCommand`, one `Execute`, and the `ErrReported` and `ErrUsage` checks
its exit code reads. Dropping it is an edit to those lines in `main` alone.
Every command file still compiles, and the CLI still runs, having lost only
what this package added. README § "One import, in `main` alone" is the full
argument a consumer reads, and the constructor exception's reasoning.

That is what makes the dependency optional in practice rather than only on
paper, and it is the property a feature is checked against before it is added:

- A feature that needs per-command data takes it from a **cobra annotation**,
  never from a call this package exports into the command files. The
  annotation key is exported for exactly this reason, and `AsNamespace` and
  `WithRecoveryHints` are sugar over writing one.
- A feature that needs consumer logic takes it as an **`Option` on `Execute`**,
  so a CLI that does not want it passes nothing.
- A feature that would require a wrapper around each command, or an ordering
  the caller has to get right, is the wrong shape. Say so rather than
  documenting the ordering.
- **An error constructor is one exception**, for the reason the README
  gives. Inferring either fact in `Execute` from the error's presence was
  tried and measured wrong. A flag mistake and an argument-count failure on
  the same line read as an unknown word, and a consumer marking usage errors
  with its own type was never reached at all.
- **`TraceForwardingTransport` is the other exception.** A CLI wraps the
  client for its own API with it, once, where it builds that client. `Execute`
  never sees that client, and an option wrapping `http.DefaultTransport` would
  send the trace and baggage to a token endpoint as well.
- **`Execute` refuses a leftover word only on a command carrying the
  namespace annotation.** The annotation is the command declaring every
  leftover word a subcommand, which an error's presence never said. An
  unmarked command is refused nothing, so the inference measured wrong above
  stays out.

**Why**: every consumer depends on this, and § Releasing gives the command that
lists them. If dropping it means editing twenty files in each of them, the dependency has stopped being a choice, and a library
nobody can leave is one nobody can disagree with.

## Constraints that must not regress

- **`Execute` composes with the caller, never replaces it.** Cobra hands back a
  working default `FlagErrorFunc` when nothing is set, so composing is safe
  either way and never silently drops a consumer's own handler.
- **A usage error is never converted into something else.** Exit code 2 is the
  only signal separating "you typed it wrong" from "it ran and failed", and it
  has to survive a consumer's classifier being loose.
- **Errors are marked, never re-prefixed.** `usageError` leaves the message
  alone: a caller printing `error:` would otherwise emit `error: usage error:
  unknown flag: --nope`. The classification travels in the error graph.
- **Every wrapper keeps `Unwrap` intact.** `errors.Is` and `errors.As` must
  still reach whatever cobra, pflag, or the consumer produced.
- **The update check never fires on the completion callback.** It runs on every
  TAB press. `completionRequested` reads the line's first word, because cobra
  adds `__complete` only inside ExecuteC, after `resolveTarget`, and a root
  taking arbitrary arguments resolves the line to itself with no error.
  `suppressed` walks the whole ancestry rather than the leaf, because
  `completion` owns a subcommand per shell and a leaf-only check misses
  `tool completion zsh` entirely.
- **Every command has its help flag before `Find` runs.** cobra adds one only
  as a command runs, and `Find` reads an unknown flag as taking a value. So
  `tool --help list` would resolve to the root with "list" swallowed.
- **goclikit records no span and installs no OpenTelemetry SDK.** The
  transport sets headers with the W3C propagators alone. `otelhttp`'s
  transport sends the same headers with no SDK installed, at about three times
  the binary cost, and an SDK with an exporter adds megabytes more.
- **Baggage passes through whole, and goclikit names none of its members.** A
  CLI adding a member of its own wraps the transport with its own
  `RoundTripper`, which sets it on the request's context first.
- **`go.mod` declares the Go floor on its `go` line and the Go that CI installs
  on its `toolchain` line.** The floor says which Go a consumer needs, so
  raising it shuts callers out. CI reads the file rather than repeating a
  version. No job tests at the floor, so a green run does not prove that the
  module works there.

## There is no zero-dependency rule here

goselfupdate has one and this package does not. Do not import that constraint
along with the code.

The rule that library holds is about **not linking `x/crypto/openpgp`**, whose
[GO-2026-5932] is the reason it exists at all. That is a deny-one rule and it
applies here too. A deny-all rule does not: this package imports cobra by
definition, and a hand-rolled edit distance sits in `usage.go` only because
cobra keeps its own unexported and pflag has none, not because importing one
would be wrong.

## Testing

`Execute` resolves the command from `os.Args`, whatever args the root carries.
Setting `os.Args` is therefore the only way to drive both the `Find` and the
cobra run from one place. `withArgs` in `execute_test.go` sets and restores it;
every `Execute` test goes through it.

`UpdateCommand` is exercised through `--check`, never through a real update —
the install path resolves the *running* executable, which under test is the
test binary.

**The not-found and namespace tests each pin one decision the obvious
implementation gets wrong.** Where a test's name in `notfound_test.go` or
`namespace_test.go` does not state that decision, the comment above it does. A
test whose setup looks arbitrary says why in a comment too. Read both before
simplifying a fixture, because several pass for the wrong reason once their
setup is tidied. Each failed alone under the mutation that reverses its
decision before it was trusted. A new test of either kind states its decision
in its name or in the comment above it.

**A fix for a fault seen in a consumer is run in that consumer before it
lands.** The roots this suite assembles in-package are one shape of caller.
A consumer may mark its errors, wire its root or pass its options differently.
A fix keyed on one shape once passed every test here and reached one of five
consumers. In the consumer's checkout, point it at this one and build it:

```bash
go mod edit -replace github.com/datapointchris/goclikit=<path to this checkout>
go build ./...
```

Then run the command line that showed the fault, and drop the `replace` before
committing in the consumer. Where no consumer can be reached, the commit or PR
body says so, rather than letting a fixture here stand in for it.

## Releasing

Push to main. The workflow validates on three operating systems and then tags,
so the conventional-commit type is what picks the version. A tag cannot be
retracted once the module proxy caches it, only superseded — which is why the
checks run before the tag exists rather than after it.

`allow-initial-development-versions` holds this on 0.x. Drop that input when
the API is settled enough to promise compatibility.

Then bump the consumers, which are whatever declares the module rather than a
list that goes stale here. A consumer's `go.mod` may sit at its repo's root or
in a subdirectory such as `cli/`, so the search walks every depth:

```bash
rg -l --glob go.mod datapointchris/goclikit <directory holding your checkouts>
```

## Never write the breaking-change trailer in a commit message

Those words — either number, colon or not, subject or body — cut a major
release once this repo is at v1 or later, and that major is an outage rather
than a version. On 0.x, `allow-initial-development-versions` cuts them as a
minor. `commit-analyzer-cz` matches them unanchored against the raw message and
ORs the result with the configured major rules, so `.semrelrc` cannot stop it
and it majors even a `fix:` commit.

The module path carries no `/vN` suffix, so once a v2 exists `go get …@latest`
cannot see it and silently resolves the highest v1 instead. **The ban covers a
commit that merely discusses the trailer.** Name it some other way — "that
marker" — and never quote it.

The release workflow reads this repo's own `.semrelrc`, and there is none, so
no commit subject maps to a major. Reaching 1.0 is dropping
`allow-initial-development-versions`, and v1 needs no path suffix. A deliberate
v2 or later needs a `.semrelrc` mapping `chore(release-major)` to a major, and
the same release adds `/v2` to the module path.

Recovery from an accidental major is not a history rewrite. Delete the major's
releases and tags, remote and local, then tag a baseline on `main` above the
offending commit and push it. Without the baseline the commit stays in the
analyzed range and the next push cuts the major again.

[GO-2026-5932]: https://pkg.go.dev/vuln/GO-2026-5932
