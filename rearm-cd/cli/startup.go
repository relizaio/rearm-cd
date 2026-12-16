/*
The MIT License (MIT)

Copyright (c) 2022-2026 Reliza Incorporated (Reliza (tm), https://reliza.io)

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"),
to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense,
and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY,
WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*/
package cli

import (
	"fmt"
	"io"
	"os"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// agentMode is the setting MODE (chart value mode), parsed once at start.
type agentMode string

const (
	StandaloneMode   agentMode = "STANDALONE"
	ExistingArgoMode agentMode = "EXISTING_ARGO"
	NewArgoMode      agentMode = "NEW_ARGO"
)

// unknownModeLine is logged once at start when MODE holds a text that is none
// of the three words.
const unknownModeLine = "unknown MODE, running as EXISTING_ARGO"

// parseMode reads MODE. The empty text is STANDALONE. Any other text that is
// not one of the three words runs as EXISTING_ARGO, as before, so that no
// installation changes its mode by an upgrade; known is then false.
func parseMode(text string) (mode agentMode, known bool) {
	switch agentMode(text) {
	case "", StandaloneMode:
		return StandaloneMode, true
	case ExistingArgoMode:
		return ExistingArgoMode, true
	case NewArgoMode:
		return NewArgoMode, true
	}
	return ExistingArgoMode, false
}

// isArgoMode is true for the two modes that deploy through Argo CD.
func (m agentMode) isArgoMode() bool {
	return m != StandaloneMode
}

// exitProcess is the one os.Exit of the module; a test puts a recorder here.
var exitProcess = os.Exit

// cannotStartMessage is the message of the one line a stop at start logs.
const cannotStartMessage = "rearm-cd cannot start"

// stopOutput is where a stop at start writes its line when the agent's logger
// could not be built: the standard error stream through the output rule. A
// test puts a buffer here.
var stopOutput io.Writer = maskedStderr()

// noStack enables zap's stacktrace field at no level.
var noStack = zap.LevelEnablerFunc(func(zapcore.Level) bool { return false })

// stopLog is the agent's logger for the lines of a stop at start: the same
// logger and output, without the stacktrace field the production
// configuration adds to every error line. A stop is a configuration answer,
// not a crash, and needs no stack.
func stopLog() *zap.SugaredLogger {
	return sugar.WithOptions(zap.AddStacktrace(noStack))
}

// StopAtStart ends the process before its first pass: one error line with the
// message "rearm-cd cannot start", the field reason and the fields given, then
// exit status 1. Kubernetes starts the process again with its back-off. It is
// a configuration answer, not a crash, so it logs no stack (stopLog). Before
// the agent's logger exists (it could not be built) the line is written to the
// standard error stream as plain text with the reason only.
func StopAtStart(reason string, fields ...interface{}) {
	if sugar == nil {
		fmt.Fprintln(stopOutput, cannotStartMessage+": "+reason)
	} else {
		stopLog().Errorw(cannotStartMessage, append([]interface{}{"reason", reason}, fields...)...)
	}
	exitProcess(1)
}
