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
package controller

import (
	"os"
	"reflect"
	"testing"
)

func TestOnlyCheckedNamesAreDeploymentDirectories(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"ns-a---shop", "x", "Ns---x", "ns-a---a_b", "watcher", "lost+found"} {
		if err := os.MkdirAll("workspace/"+dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// A link to a directory is not a deployment directory, whatever its name.
	if err := os.Symlink(t.TempDir(), "workspace/ns-a---link"); err != nil {
		t.Fatal(err)
	}
	existing, unknown := collectExistingDeployments()
	var names []string
	for name, seen := range existing {
		if seen {
			t.Fatalf("%s is marked as seen", name)
		}
		names = append(names, name.String())
	}
	if !reflect.DeepEqual(names, []string{"ns-a---shop"}) {
		t.Fatalf("deployment directories %q", names)
	}
	if !reflect.DeepEqual(unknown, []string{"Ns---x", "ns-a---a_b", "x"}) {
		t.Fatalf("unknown directories %q", unknown)
	}
}
