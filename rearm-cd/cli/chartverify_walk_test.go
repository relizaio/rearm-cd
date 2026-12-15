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

// TPF-343 child 1, mutation round: the comparison of a chart directory with
// what this process unpacked (T-4008) for every file and every directory of
// charts of N = 1 to 6 and 10 files: the entry k, for every k, is changed,
// removed, replaced by a link, a directory or a pipe, and things are added.
// Only the tree that was unpacked, and the one file the agent writes at the
// top, is the chart directory.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// walkFiles are the files of a chart of n files: real-shaped names with a
// capital, a dot, a plus sign, a non-ASCII letter, two levels, and a long name;
// their content differs by file.
func walkFiles(n int) map[string]string {
	files := map[string]string{
		"shop/Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 1.2.3+build.5\n",
		"shop/templates/base.yaml": "kind: Service\n",
	}
	patterns := []string{
		"shop/values.yaml",
		"shop/templates/Deployment.yaml",
		"shop/templates/_helpers.tpl",
		"shop/charts/Sub.Chart-2/values.yaml",
		"shop/templates/caf\u00e9.yaml",
		"shop/crds/a/b/c/" + strings.Repeat("long", 20) + ".yaml",
	}
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("shop/templates/t%02d+x.yaml", i)
		if i < len(patterns) {
			name = patterns[i]
		}
		files[name] = fmt.Sprintf("kind: ConfigMap\nmetadata:\n  name: n%d\n  data: %s\n", i, strings.Repeat("x", 30*i+1))
	}
	return files
}

func walkOrder(files map[string]string) []string {
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sortStrings(names)
	return names
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// walkChart unpacks a chart of the files and empty directories as the chart
// step does, and gives the deployment directory with its manifest.
func walkChart(t *testing.T, files map[string]string, emptyDirs []string) (string, *deploymentDir, chartManifest) {
	t.Helper()
	var entries []tarEntry
	for _, dir := range emptyDirs {
		entries = append(entries, tarEntry{name: dir + "/"})
	}
	for _, name := range walkOrder(files) {
		entries = append(entries, tarEntry{name: name, body: files[name]})
	}
	dir, d := storedIn(t, buildArchive(t, entries...))
	if err := d.unpackChartArchive("shop"); err != nil {
		t.Fatal(err)
	}
	s, ok := d.chartStateOf("shop")
	if !ok {
		t.Fatal("nothing was remembered")
	}
	if !d.chartDirectoryMatches("shop", s.manifest) {
		t.Fatal("the chart directory it just unpacked differs from its manifest")
	}
	return dir, d, s.manifest
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

// The chart of N files, with the entry k changed in each way that is not the
// unpacked file: the directory differs. The controls change nothing that the
// manifest holds (the modification time, the mode) and the directory matches.
func TestEveryFileOfTheChartDirectoryIsComparedWithWhatWasUnpacked(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10} {
		files := walkFiles(n)
		names := walkOrder(files)
		for k, name := range names {
			for _, c := range []struct {
				what   string
				change func(t *testing.T, dir, path string)
				same   bool
			}{
				{"one byte changed", func(t *testing.T, dir, path string) {
					b, _ := os.ReadFile(path)
					b[len(b)/2] ^= 1
					mustWrite(t, path, string(b))
				}, false},
				{"a byte added", func(t *testing.T, dir, path string) {
					b, _ := os.ReadFile(path)
					mustWrite(t, path, string(b)+"\n")
				}, false},
				{"made empty", func(t *testing.T, dir, path string) { mustWrite(t, path, "") }, false},
				{"removed", func(t *testing.T, dir, path string) { os.Remove(path) }, false},
				{"a link to a copy with the same content", func(t *testing.T, dir, path string) {
					b, _ := os.ReadFile(path)
					copyPath := filepath.Join(dir, "copy.bin")
					mustWrite(t, copyPath, string(b))
					os.Remove(path)
					if err := os.Symlink(copyPath, path); err != nil {
						t.Fatal(err)
					}
				}, false},
				{"a directory", func(t *testing.T, dir, path string) {
					os.Remove(path)
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				}, false},
				{"a pipe", func(t *testing.T, dir, path string) {
					os.Remove(path)
					if err := syscall.Mkfifo(path, 0600); err != nil {
						t.Fatal(err)
					}
				}, false},
				{"the mode changed", func(t *testing.T, dir, path string) { os.Chmod(path, 0644) }, true},
				{"the content written again", func(t *testing.T, dir, path string) {
					b, _ := os.ReadFile(path)
					mustWrite(t, path, string(b))
				}, true},
			} {
				t.Run(fmt.Sprintf("n=%d k=%d %s", n, k+1, c.what), func(t *testing.T) {
					dir, d, m := walkChart(t, files, nil)
					c.change(t, dir, filepath.Join(dir, name))
					if got := d.chartDirectoryMatches("shop", m); got != c.same {
						t.Errorf("%s of %s: matches %v, want %v", c.what, name, got, c.same)
					}
				})
			}
		}
	}
}

// Something is added: a file, a directory, a link to a file or to a directory,
// a pipe; at the top and deeper; the file the agent writes is allowed at the
// top only, as a regular file.
func TestWhatIsAddedToTheChartDirectoryMakesItDifferExceptTheCustomValuesAtTheTop(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10} {
		files := walkFiles(n)
		for _, c := range []struct {
			what string
			add  func(t *testing.T, dir string)
			same bool
		}{
			{"a file at the top", func(t *testing.T, dir string) { mustWrite(t, dir+"shop/README.md", "x") }, false},
			{"a file below", func(t *testing.T, dir string) { mustWrite(t, dir+"shop/templates/added.yaml", "x") }, false},
			{"a file two levels down", func(t *testing.T, dir string) {
				os.MkdirAll(dir+"shop/templates/x/y", 0700)
				mustWrite(t, dir+"shop/templates/x/y/z", "x")
			}, false},
			{"an empty directory at the top", func(t *testing.T, dir string) { os.Mkdir(dir+"shop/extra", 0700) }, false},
			{"an empty directory below", func(t *testing.T, dir string) { os.MkdirAll(dir+"shop/templates/extra", 0700) }, false},
			{"a link to a file", func(t *testing.T, dir string) { os.Symlink(dir+"shop/Chart.yaml", dir+"shop/link") }, false},
			{"a link to a directory", func(t *testing.T, dir string) { os.Symlink(dir+"shop", dir+"shop/templates/loop") }, false},
			{"a dangling link", func(t *testing.T, dir string) { os.Symlink("nowhere", dir+"shop/dangling") }, false},
			{"a pipe", func(t *testing.T, dir string) { syscall.Mkfifo(dir+"shop/pipe", 0600) }, false},
			{"the custom values file at the top", func(t *testing.T, dir string) { mustWrite(t, dir+"shop/"+CustomValuesFile, "replicaCount: 2\n") }, true},
			{"the custom values file one level down", func(t *testing.T, dir string) {
				mustWrite(t, dir+"shop/templates/"+CustomValuesFile, "x")
			}, false},
			{"the custom values file two levels down", func(t *testing.T, dir string) {
				os.MkdirAll(dir+"shop/a/b", 0700)
				mustWrite(t, dir+"shop/a/b/"+CustomValuesFile, "x")
			}, false},
			{"the custom values file as a link", func(t *testing.T, dir string) {
				mustWrite(t, dir+"outside.yaml", "x")
				os.Symlink(dir+"outside.yaml", dir+"shop/"+CustomValuesFile)
			}, false},
			{"the custom values file as a directory", func(t *testing.T, dir string) { os.Mkdir(dir+"shop/"+CustomValuesFile, 0700) }, false},
			{"another file with the name ending the same", func(t *testing.T, dir string) { mustWrite(t, dir+"shop/x-"+CustomValuesFile, "x") }, false},
			{"nothing", func(t *testing.T, dir string) {}, true},
		} {
			t.Run(fmt.Sprintf("n=%d %s", n, c.what), func(t *testing.T) {
				dir, d, m := walkChart(t, files, nil)
				c.add(t, dir)
				if got := d.chartDirectoryMatches("shop", m); got != c.same {
					t.Errorf("%s: matches %v, want %v", c.what, got, c.same)
				}
			})
		}
	}
}

// A chart of N empty directories (the entries of a tar that only make a
// directory): the entry k removed, replaced by a file or by a link, or one
// more directory.
func TestEveryDirectoryOfTheChartDirectoryIsComparedWithWhatWasUnpacked(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 6, 10} {
		var dirs []string
		for i := 0; i < n; i++ {
			dirs = append(dirs, fmt.Sprintf("shop/crds/d%02d.Caf\u00e9", i))
		}
		files := map[string]string{"shop/Chart.yaml": "apiVersion: v2\n"}
		for k := range dirs {
			for _, c := range []struct {
				what   string
				change func(t *testing.T, dir, path string)
			}{
				{"removed", func(t *testing.T, dir, path string) { os.Remove(path) }},
				{"a file in its place", func(t *testing.T, dir, path string) { os.Remove(path); mustWrite(t, path, "") }},
				{"a link in its place", func(t *testing.T, dir, path string) {
					os.Remove(path)
					os.Mkdir(dir+"elsewhere", 0700)
					os.Symlink(dir+"elsewhere", path)
				}},
				{"a directory added in it", func(t *testing.T, dir, path string) { os.Mkdir(path+"/more", 0700) }},
				{"renamed to another empty directory", func(t *testing.T, dir, path string) {
					if err := os.Rename(path, path+"-moved"); err != nil {
						t.Fatal(err)
					}
				}},
			} {
				t.Run(fmt.Sprintf("n=%d k=%d %s", n, k+1, c.what), func(t *testing.T) {
					dir, d, m := walkChart(t, files, dirs)
					c.change(t, dir, dir+dirs[k])
					if d.chartDirectoryMatches("shop", m) {
						t.Errorf("%s of %s: the directory matches", c.what, dirs[k])
					}
				})
			}
		}
	}
}

// The chart directory itself is a link, or a file, with the right content
// behind it; and the chart directory is missing.
func TestAChartDirectoryThatIsALinkOrAFileOrMissingDiffers(t *testing.T) {
	files := walkFiles(3)
	for name, change := range map[string]func(t *testing.T, dir string){
		"a link to a copy": func(t *testing.T, dir string) {
			if err := os.Rename(dir+"shop", dir+"shop.copy"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("shop.copy", dir+"shop"); err != nil {
				t.Fatal(err)
			}
		},
		"a file": func(t *testing.T, dir string) {
			os.RemoveAll(dir + "shop")
			mustWrite(t, dir+"shop", "x")
		},
		"missing": func(t *testing.T, dir string) { os.RemoveAll(dir + "shop") },
	} {
		t.Run(name, func(t *testing.T) {
			dir, d, m := walkChart(t, files, nil)
			change(t, dir)
			if d.chartDirectoryMatches("shop", m) {
				t.Error("the chart directory matches")
			}
		})
	}
}

// The comparison is of the whole SHA-256 of each file: a manifest whose value
// is the same up to its first 8, 16 or 63 characters is not the file.
func TestAFileIsComparedByTheWholeOfItsSha256(t *testing.T) {
	dir, d, m := walkChart(t, walkFiles(3), nil)
	_ = dir
	for _, keep := range []int{8, 16, 32, 63} {
		forged := newChartManifest()
		for p := range m.dirs {
			forged.dirs[p] = true
		}
		for p, h := range m.files {
			forged.files[p] = h
		}
		forged.files["shop/Chart.yaml"] = m.files["shop/Chart.yaml"][:keep] + strings.Repeat("0", 64-keep)
		if d.chartDirectoryMatches("shop", forged) {
			t.Errorf("the first %d characters of the value were enough", keep)
		}
	}
}

// What the manifest lists and the directory lacks, a file or a directory,
// and the other way round; an unlisted file the walk cannot open.
func TestAManifestOfMoreOrLessThanTheDirectoryHoldsDiffers(t *testing.T) {
	_, d, m := walkChart(t, walkFiles(3), []string{"shop/crds"})
	more := newChartManifest()
	less := newChartManifest()
	for p := range m.dirs {
		more.dirs[p], less.dirs[p] = true, true
	}
	for p, h := range m.files {
		more.files[p], less.files[p] = h, h
	}
	more.files["shop/not-there.yaml"] = m.files["shop/Chart.yaml"]
	if d.chartDirectoryMatches("shop", more) {
		t.Error("a manifest with a file more matches")
	}
	more.files = less.files
	more.dirs["shop/not-there"] = true
	if d.chartDirectoryMatches("shop", more) {
		t.Error("a manifest with a directory more matches")
	}
	delete(less.dirs, "shop/crds")
	if d.chartDirectoryMatches("shop", less) {
		t.Error("a manifest with a directory less matches")
	}
	delete(less.files, "shop/Chart.yaml")
	less.dirs["shop/crds"] = true
	if d.chartDirectoryMatches("shop", less) {
		t.Error("a manifest with a file less matches")
	}
}

// The walk reads at most one byte more than the largest content the unpacking
// takes, so that a file that grew past the 100 MiB is not the file that was
// unpacked even when its first 100 MiB are: a manifest forged for the first
// 100 MiB of a file of 100 MiB and one byte does not match the directory.
func TestAFileOneByteBeyondTheUnpackedLimitIsNotTheUnpackedFile(t *testing.T) {
	dir, d, m := walkChart(t, walkFiles(2), nil)
	path := dir + "shop/Chart.yaml"
	data := make([]byte, maxUnpackedBytes+1)
	for i := range data {
		data[i] = byte('a' + i%23)
	}
	mustWrite(t, path, string(data))
	forged := newChartManifest()
	for p := range m.dirs {
		forged.dirs[p] = true
	}
	for p, h := range m.files {
		forged.files[p] = h
	}
	forged.files["shop/Chart.yaml"] = sha256Text(data[:maxUnpackedBytes])
	if d.chartDirectoryMatches("shop", forged) {
		t.Error("a file one byte larger than the limit matches the manifest of its first 100 MiB")
	}
	mustWrite(t, path, string(data[:maxUnpackedBytes]))
	forged.files["shop/Chart.yaml"] = sha256Text(data[:maxUnpackedBytes])
	if !d.chartDirectoryMatches("shop", forged) {
		t.Error("a file of exactly the limit does not match its manifest")
	}
}
