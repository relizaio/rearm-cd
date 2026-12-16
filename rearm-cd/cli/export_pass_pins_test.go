package cli

import "testing"

// A second export for the tests of the pass: the recorded commands with their
// inputs, which Commands leaves out.

// Full is the recorded commands, each with its input.
func (p *PassRecorder) Full() []Rec { return append([]Rec(nil), p.r.cmds...) }

// DefaultOfCliGo is the default of cli.go the workflow moves for name
// (TPF-371 F-1): tests of the pass take the watcher's default version from it
// instead of writing it out.
func DefaultOfCliGo(t testing.TB, name string) string { t.Helper(); return defaultOfCliGo(t, name) }
