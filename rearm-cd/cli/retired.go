/*
The MIT License (MIT)

Copyright (c) 2022-2023 Reliza Incorporated (Reliza (tm), https://reliza.io)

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
	"os"
	"strings"
)

// retiredWatcherDataSuffix ends the name of a file that earlier versions wrote
// into the top of the workspace, once per namespace, and that nothing reads.
const retiredWatcherDataSuffix = "-watcher-helm.json"

// RemoveRetiredFiles deletes, once at every start, the files that earlier
// versions left at the top of the workspace and that nothing reads. Only an
// entry directly under workspace/ that is a regular file (a link is not
// followed and not removed) and whose name ends in the retired suffix is
// deleted. A directory, a link and a file deeper down are left alone. Under dry run it removes nothing and logs the count that
// would be removed.
func RemoveRetiredFiles() {
	entries, err := os.ReadDir("workspace")
	if err != nil {
		if !os.IsNotExist(err) {
			sugar.Error("Could not list the workspace for retired files: ", err)
		}
		return
	}
	removed := 0
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), retiredWatcherDataSuffix) {
			continue
		}
		if DryRun {
			removed++
			continue
		}
		if err := os.Remove("workspace/" + entry.Name()); err != nil {
			sugar.Error("Could not remove a retired file: ", err)
			continue
		}
		removed++
	}
	if removed > 0 && DryRun {
		sugar.Infow("DRY_RUN: would remove retired files", "count", removed)
	} else if removed > 0 {
		sugar.Infow("retired files removed", "count", removed)
	}
}
