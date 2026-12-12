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

// The file and text operations that the agent used to chain behind a program
// on a shell line (pipes, redirections, file name patterns, small utilities).
// Nothing here starts a program.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const noPrevValuesText = "no prev values file present yet\n"

// encodeBase64 is `base64 -w 0`: the standard encoding with no line break.
func encodeBase64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// decodeBase64Text is `base64 -d` of a program's output. Text that does not
// decode gives the empty text, as an empty or failed read does.
func decodeBase64Text(s string) string {
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	return string(decoded)
}

// countLines is `wc -l`: the number of line breaks.
func countLines(s string) int {
	return strings.Count(s, "\n")
}

// outputLines splits a program's output into its lines, without the empty
// text after a final line break.
func outputLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// linesHolding is `grep <text>` with a plain text, not a pattern: the lines
// of the output that hold the text.
func linesHolding(s string, text string) []string {
	var held []string
	for _, line := range outputLines(s) {
		if strings.Contains(line, text) {
			held = append(held, line)
		}
	}
	return held
}

// firstFieldsJoined is `awk '{ print $1 }'` followed by the removal of the
// line breaks that the callers did: the first blank-separated field of every
// line, joined with nothing.
func firstFieldsJoined(lines []string) string {
	var b strings.Builder
	for _, line := range lines {
		if fields := strings.Fields(line); len(fields) > 0 {
			b.WriteString(fields[0])
		}
	}
	return b.String()
}

// removeChartFiles removes the unpacked chart and its archives from a
// deployment's directory: `rm -rf <dir><chart>/` and `rm -rf <dir><chart>*.tgz`.
// The chart part is never read as a pattern. A chart part of "." or ".." is
// refused and nothing is removed: rm refuses both, os.RemoveAll only the first,
// and ".." would empty the directory above.
func removeChartFiles(dir string, chart string) {
	if chart == "." || chart == ".." {
		sugar.Error("refused to remove the chart files of ", dir, ": the chart part is ", chart)
		return
	}
	if err := os.RemoveAll(dir + chart + "/"); err != nil {
		sugar.Error("Failed to remove unpacked chart: ", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			sugar.Error("Failed to read the deployment directory: ", err)
		}
		return
	}
	for _, e := range entries {
		name := e.Name()
		if len(name) < len(chart)+len(".tgz") || !strings.HasPrefix(name, chart) || !strings.HasSuffix(name, ".tgz") {
			continue
		}
		// The shell's * does not match a leading dot.
		if chart == "" && strings.HasPrefix(name, ".") {
			continue
		}
		if err := os.RemoveAll(dir + name); err != nil {
			sugar.Error("Failed to remove chart archive: ", err)
		}
	}
}

// chartArchives is `<dir>*.tgz`: the names in the directory that end with
// .tgz and do not begin with a dot, sorted, each with the directory in front.
// The directory itself is never read as a pattern.
func chartArchives(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var archives []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".tgz") && !strings.HasPrefix(name, ".") {
			archives = append(archives, dir+name)
		}
	}
	return archives
}

// chartDigests is `sha256sum <dir>*.tgz | cut -f 1 -d ' '` with the line
// breaks removed: the lower-case hex SHA-256 of every archive, joined with
// nothing. No archive: the empty text.
func chartDigests(dir string) string {
	var b strings.Builder
	for _, archive := range chartArchives(dir) {
		digest, err := fileSha256(archive)
		if err != nil {
			sugar.Error("Failed to compute chart digest: ", err)
			continue
		}
		b.WriteString(digest)
	}
	return b.String()
}

// fileSha256 is the lower-case hex SHA-256 of a file.
func fileSha256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// writeLastVersion is `echo <version> > <file>`: the version and a line break.
func writeLastVersion(path string, version string) error {
	return os.WriteFile(path, []byte(version+"\n"), 0644)
}

// noLastVersion is what a missing or unusable last_version reads as.
const noLastVersion = "none"

// maxLastVersionBytes is the largest last_version that is read.
const maxLastVersionBytes = 256

// readLastVersion is `cat <file> || echo -n 'none'`, for a file of at most
// 256 bytes; a larger one reads as none too.
func readLastVersion(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return noLastVersion
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLastVersionBytes+1))
	if err != nil || len(data) > maxLastVersionBytes {
		return noLastVersion
	}
	return string(data)
}

// copyPrevValues is `cp <src> <dst> || echo 'no prev values file present yet' > <dst>`.
// It returns an error only when the fallback write fails too.
func copyPrevValues(src string, dst string) error {
	if err := copyFile(src, dst); err == nil {
		return nil
	}
	return os.WriteFile(dst, []byte(noPrevValuesText), 0644)
}

func copyFile(src string, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, info.Mode().Perm())
}

// setChartAppVersion replaces every line that begins with appVersion: by
// `appVersion: "<v>"`, the version as one JSON string, which YAML reads as a
// double-quoted text: a colon, a # or a quote in it stays part of the value,
// and a version that looks like a number stays a text. Every other byte stays,
// and the file is replaced through a temporary file in the same directory.
// Without such a line the file is not touched. A version with a line break is
// still refused, as a second line behind the rule APP_VERSION.
func setChartAppVersion(path string, version string) error {
	if strings.Contains(version, "\n") {
		return errors.New("refused to set the chart's appVersion: the version holds a line break")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.SplitAfter(string(data), "\n")
	changed := false
	for i, line := range lines {
		if !strings.HasPrefix(line, "appVersion:") {
			continue
		}
		ending := ""
		if strings.HasSuffix(line, "\n") {
			ending = "\n"
		}
		lines[i] = "appVersion: " + jsonString(version) + ending
		changed = true
	}
	if !changed {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".chart-app-version-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, writeErr := tmp.WriteString(strings.Join(lines, ""))
	closeErr := tmp.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		writeErr = os.Chmod(tmpName, info.Mode().Perm())
	}
	if writeErr == nil {
		writeErr = os.Rename(tmpName, path)
	}
	if writeErr != nil {
		os.Remove(tmpName)
		return fmt.Errorf("set the chart's appVersion: %w", writeErr)
	}
	return nil
}
