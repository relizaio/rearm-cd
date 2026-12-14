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

// TPF-356 mutation round 4: the guards of the file calls look at names. The
// lists of those names (fileCalls for the plain guard, fileCalls and strictOs
// for the strict one) were checked only through themselves: a test that loops
// over the map passes when a name is taken out of it, and the exempt places
// were pinned for the plain guard only. These tests carry the names as
// literals and run both guards over every exempt place.

import (
	"strings"
	"testing"
)

// theFileFunctionsOfOs are the functions of package os that open, read, write,
// list, change or remove a file or a directory: both guards catch each one.
var theFileFunctionsOfOs = []string{
	"Create", "CreateTemp", "OpenFile", "Open", "WriteFile", "ReadFile", "ReadDir", "Stat", "Lstat",
	"MkdirAll", "Mkdir", "MkdirTemp", "Remove", "RemoveAll", "Rename", "Symlink", "Link", "Chmod",
	"Truncate", "OpenRoot",
}

// theFileFunctionsOfOsForTheStrictGuard are caught by the strict guard beside those.
var theFileFunctionsOfOsForTheStrictGuard = []string{
	"DirFS", "CopyFS", "Chown", "Lchown", "Chtimes", "Readlink", "NewFile", "Pipe", "Chdir",
}

func plantedCall(pkg, name string) map[string][]byte {
	return map[string][]byte{pkg + "/planted.go": []byte("package " + pkg + "\nimport \"os\"\nfunc planted() { os." + name + "() }")}
}

func TestEachFileFunctionOfOsIsCaughtByNameInBothPackagesByTheGuardsThatListIt(t *testing.T) {
	for _, pkg := range []string{"cli", "controller"} {
		for _, name := range theFileFunctionsOfOs {
			for guard, check := range map[string]func(map[string][]byte) ([]violation, error){"plain": checkFileCalls, "strict": strictFileCalls} {
				found, err := check(plantedCall(pkg, name))
				if err != nil || len(found) != 1 || found[0].what != "os."+name+" in planted" || found[0].line != 3 {
					t.Errorf("%s guard, os.%s in %s: %v %v", guard, name, pkg, found, err)
				}
			}
		}
		for _, name := range theFileFunctionsOfOsForTheStrictGuard {
			found, err := strictFileCalls(plantedCall(pkg, name))
			if err != nil || len(found) != 1 || found[0].what != "os."+name+" in planted" {
				t.Errorf("strict guard, os.%s in %s: %v %v", name, pkg, found, err)
			}
		}
	}
}

// Each exempt place exempts its own function in its own file and nothing
// else, in the plain guard and in the strict one: another function of the
// same file, the same name in another file (an exempt one too), and the same
// name in the other package are all caught.
func TestEachExemptPlaceExemptsItselfAloneInBothGuards(t *testing.T) {
	files := map[string]bool{}
	for key := range elsewhere {
		file, _, _ := strings.Cut(key, ":")
		files[file] = true
	}
	for guard, check := range map[string]func(map[string][]byte) ([]violation, error){"plain": checkFileCalls, "strict": strictFileCalls} {
		planted := func(file, fn string) []violation {
			pkg := file[:strings.Index(file, "/")]
			src := "package " + pkg + "\nimport \"os\"\nfunc " + fn + "() { os.Remove(\"x\") }"
			found, err := check(map[string][]byte{file: []byte(src)})
			if err != nil {
				t.Fatal(err)
			}
			return found
		}
		for key := range elsewhere {
			file, fn, _ := strings.Cut(key, ":")
			if found := planted(file, fn); len(found) != 0 {
				t.Errorf("%s: %s is not exempt: %v", guard, key, found)
			}
			if found := planted(file, fn+"Again"); len(found) != 1 {
				t.Errorf("%s: a function beside %s in its file is exempt: %v", guard, key, found)
			}
			if found := planted("cli/planted.go", fn); len(found) != 1 {
				t.Errorf("%s: the name %s is exempt in a file of no list: %v", guard, fn, found)
			}
			if found := planted("controller/"+file[strings.Index(file, "/")+1:], fn); len(found) != 1 {
				t.Errorf("%s: the name %s is exempt in the controller: %v", guard, key, found)
			}
			for other := range files {
				if other != file {
					if found := planted(other, fn); len(found) != 1 {
						t.Errorf("%s: the name %s is exempt in %s: %v", guard, key, other, found)
					}
				}
			}
		}
	}
}
