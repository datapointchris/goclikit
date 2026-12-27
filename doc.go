// Package goclikit is what a cobra CLI's main calls instead of
// [cobra.Command.Execute].
//
// A bare cobra tree leaves the same questions to each program. Every program
// that answers them separately answers them differently, so this package
// answers them once. Which exit code a mistyped line gets, which flag was
// meant, and what to run after a not-found are among them. The README's
// "Which surface answers which question" table lists every question beside
// the function or option that answers it.
//
// [UpdateCommand] is the reason [github.com/datapointchris/goselfupdate] is a
// dependency rather than a sibling. It returns the update subcommand, and
// [Execute] races the version check alongside whatever else was typed.
//
// # One import, in main alone
//
//	func main() {
//		root := newRootCommand()
//		root.AddCommand(goclikit.UpdateCommand(cfg))
//
//		if err := goclikit.Execute(context.Background(), root, autoCfg); err != nil {
//			if !errors.Is(err, goclikit.ErrReported) {
//				fmt.Fprintln(os.Stderr, "error:", err)
//			}
//			if errors.Is(err, goclikit.ErrUsage) {
//				os.Exit(2)
//			}
//			os.Exit(1)
//		}
//	}
//
// Nothing else in a consuming CLI needs this package, bar the error values
// [UsageError] and [UnknownCommand] a command may return, and the
// [TraceForwardingTransport] its API client is built with. A tool that wants to
// answer a mistake its own way edits the AddCommand, the Execute and the two
// sentinel checks in main, and everything it wrote itself still compiles. The
// README's "One import" section gives the reasoning, and how a command file
// writes an annotation without importing this package.
//
// # Subpackages
//
// [github.com/datapointchris/goclikit/timewindow] reads --since and --until
// into two instants. It imports nothing from this package, so a command file
// calling it does not count against the one import above.
//
// [cobra]: https://github.com/spf13/cobra
package goclikit
