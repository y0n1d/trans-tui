package runtime

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// The runtime owns signal handling: a signal cancels the NotifyContext, which
// removes the socket and then quits the program. Bubble Tea must NOT install
// its own handler alongside it.
//
// Two handlers deadlock rather than merely race. bubbletea's handler sends
// QuitMsg with an unguarded `p.msgs <- QuitMsg{}` on an unbuffered channel
// (tea.go:681); our p.Quit() uses a context-guarded select on the same
// channel. If ours wins the single receive, bubbletea's goroutine blocks
// forever in a plain send, so channelHandlers.shutdown — which waits for that
// goroutine's channel to close, and which Program.Run calls after the event
// loop returns — never returns. The process hangs after having already
// removed its socket, leaving a TUI that answers nothing and cannot be
// killed by a second SIGTERM.
//
// This is a probabilistic failure (10 of 40 SIGTERM runs before the fix, 0 of
// 25 after), and every in-process test would have to win that race to see it,
// so this guards the invariant structurally instead of trying to reproduce
// the hang: runServer must construct the program with
// tea.WithoutSignalHandler().
func TestProgramDisablesBubbleTeaSignalHandler(t *testing.T) {
	const file = "lifecycle.go"

	fset := token.NewFileSet()
	pkg, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", file, err)
	}

	var found, ok bool
	ast.Inspect(pkg, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			return true
		}
		sel, isSel := call.Fun.(*ast.SelectorExpr)
		if !isSel || sel.Sel.Name != "NewProgram" {
			return true
		}
		found = true
		for _, arg := range call.Args {
			inner, isCall := arg.(*ast.CallExpr)
			if !isCall {
				continue
			}
			is, isSel := inner.Fun.(*ast.SelectorExpr)
			if isSel && is.Sel.Name == "WithoutSignalHandler" {
				ok = true
			}
		}
		return true
	})

	if !found {
		t.Fatalf("no tea.NewProgram call found in %s; update this test", file)
	}
	if !ok {
		t.Fatal("tea.NewProgram must be built with tea.WithoutSignalHandler(): " +
			"bubbletea's own signal goroutine deadlocks against the runtime's " +
			"p.Quit() on the unbuffered message channel (see the test comment)")
	}
}
