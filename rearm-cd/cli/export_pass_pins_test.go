package cli

// A second export for the tests of the pass: the recorded commands with their
// inputs, which Commands leaves out.

// Full is the recorded commands, each with its input.
func (p *PassRecorder) Full() []Rec { return append([]Rec(nil), p.r.cmds...) }
