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

// The chart archive is unpacked in Go, into <dir>.unpack/<chart>/ beside the
// chart directory, and nowhere else. The archive is the bytes that were
// compared with a digest ReARM names (cli/chartverify.go), at most
// maxArchiveBytes; the chart directory is swapped in afterwards.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// The limits of the unpacking. They are variables only so that a test can
// lower them.
var (
	// maxUnpackedBytes is helm's own figure for the unpacked size of a chart.
	maxUnpackedBytes int64 = 100 * 1024 * 1024
	// maxArchiveEntries is the number of headers that are read.
	maxArchiveEntries = 10000
)

// entryHeaderBytes is what every entry counts towards maxUnpackedBytes: the
// size of its header, so that entries without content are counted too.
const entryHeaderBytes = 512

// entryStreamSlack is what the tar stream may hold beyond the counted bytes
// for each entry: the padding of its data and the records of its extended
// (PAX) or long name headers, which the tar reader consumes inside Next where
// the loop below cannot count them.
const entryStreamSlack = 4096

// maxStreamBytes is the most the tar reader may read from the unpacked
// stream: the unpacked limit, the slack of every entry the limit allows and
// the end of the archive. An archive whose header records exceed it is refused.
func maxStreamBytes() int64 {
	return maxUnpackedBytes + int64(maxArchiveEntries+2)*entryStreamSlack
}

// boundedStream fails, rather than ends, once more than n bytes are read.
type boundedStream struct {
	r io.Reader
	n int64
}

func (b *boundedStream) Read(p []byte) (int, error) {
	if b.n < 0 {
		return 0, errors.New("the unpacked stream is over the limit")
	}
	if int64(len(p)) > b.n+1 {
		p = p[:b.n+1]
	}
	k, err := b.r.Read(p)
	b.n -= int64(k)
	if b.n < 0 {
		return 0, errors.New("the unpacked stream is over the limit")
	}
	return k, err
}

// unpackChart unpacks a checked archive into <dir>.unpack/<chart>/, after
// .unpack was emptied (mode 0700), and gives what it unpacked: every file with
// the SHA-256 of the bytes written, and every directory. It takes the archive
// only as a checkedArchive, which only the comparison makes, so what is
// unpacked is what was compared. On a refusal .unpack is removed and the error
// carries the rule CHART_ARCHIVE and nothing of the archive.
func (d *deploymentDir) unpackChart(archive checkedArchive, chart string) (chartManifest, error) {
	if err := d.removeAll(unpackDirName); err != nil {
		return chartManifest{}, err
	}
	if err := d.root.Mkdir(unpackDirName, 0700); err != nil {
		return chartManifest{}, err
	}
	m, err := d.unpackInto(archive, chart)
	if err != nil {
		d.removeAll(unpackDirName)
		sugar.Errorw("A chart archive was refused", "rule", string(RuleChartArchive), "reason", err.Error())
		return chartManifest{}, refused(RuleChartArchive)
	}
	return m, nil
}

// readArchive reads an archive file of the deployment directory into memory,
// once: a regular file of at most maxArchiveBytes. A file that cannot be read
// so is refused like an archive that cannot be unpacked: the reason is logged
// and the error carries the rule CHART_ARCHIVE only.
func (d *deploymentDir) readArchive(name string) ([]byte, error) {
	data, err := d.readArchiveData(name)
	if err != nil {
		sugar.Errorw("A chart archive was refused", "rule", string(RuleChartArchive), "reason", err.Error())
		return nil, refused(RuleChartArchive)
	}
	return data, nil
}

func (d *deploymentDir) readArchiveData(name string) ([]byte, error) {
	info, err := d.regularInfo(name)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxArchiveBytes {
		return nil, errors.New("the archive is larger than the limit")
	}
	f, err := d.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxArchiveBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxArchiveBytes {
		return nil, errors.New("the archive is larger than the limit")
	}
	return data, nil
}

func (d *deploymentDir) unpackInto(archive checkedArchive, chart string) (chartManifest, error) {
	m := newChartManifest()
	root, err := d.root.OpenRoot(unpackDirName)
	if err != nil {
		return m, err
	}
	defer root.Close()
	if int64(len(archive.checkedBytes)) > maxArchiveBytes {
		return m, errors.New("the archive is larger than the limit")
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive.checkedBytes))
	if err != nil {
		return m, err
	}
	defer gz.Close()
	tr := tar.NewReader(&boundedStream{r: gz, n: maxStreamBytes()})
	// The chart directory is there even for an archive without entries, so
	// that it can be swapped in.
	if err := root.Mkdir(chart, 0700); err != nil {
		return m, err
	}
	m.dirs[chart] = true

	// addDirs records a directory and every directory above it up to the
	// chart directory.
	addDirs := func(dir string) {
		for dir != "." && dir != "/" && dir != "" {
			m.dirs[dir] = true
			if dir == chart {
				return
			}
			dir = path.Dir(dir)
		}
	}
	var total int64
	entries := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return m, err
		}
		entries++
		if entries > maxArchiveEntries {
			return m, errors.New("too many entries")
		}
		total += entryHeaderBytes
		if total > maxUnpackedBytes {
			return m, errors.New("the unpacked size is over the limit")
		}
		switch hdr.Typeflag {
		case tar.TypeXGlobalHeader:
			continue
		case tar.TypeDir, tar.TypeReg, tar.TypeRegA:
		default:
			return m, fmt.Errorf("an entry of a kind that is not allowed (%c)", hdr.Typeflag)
		}
		name, skip, err := entryName(hdr.Name, chart)
		if err != nil {
			return m, err
		}
		if skip {
			// A skipped entry (a regular file named . or ./) is still read to
			// reach the next header, so its data counts toward the limit.
			if hdr.Typeflag != tar.TypeDir {
				if hdr.Size < 0 || total+hdr.Size > maxUnpackedBytes {
					return m, errors.New("the unpacked size is over the limit")
				}
				total += hdr.Size
			}
			continue
		}
		isDir := hdr.Typeflag == tar.TypeDir || (hdr.Typeflag == tar.TypeRegA && strings.HasSuffix(hdr.Name, "/"))
		if isDir {
			if err := root.MkdirAll(name, 0700); err != nil {
				return m, err
			}
			addDirs(name)
			continue
		}
		if hdr.Size < 0 || total+hdr.Size > maxUnpackedBytes {
			return m, errors.New("the unpacked size is over the limit")
		}
		if name == chart {
			return m, errors.New("a file where the chart directory belongs")
		}
		if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
			return m, err
		}
		addDirs(path.Dir(name))
		// A second entry of the same name replaces the first.
		root.Remove(name)
		out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return m, err
		}
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(out, h), io.LimitReader(tr, hdr.Size))
		closeErr := out.Close()
		if copyErr != nil {
			return m, copyErr
		}
		if closeErr != nil {
			return m, closeErr
		}
		if n != hdr.Size {
			return m, errors.New("a truncated entry")
		}
		m.files[name] = hex.EncodeToString(h.Sum(nil))
		total += n
	}
	return m, nil
}

// entryName cleans the name of an entry. An absolute name or one with a ..
// part is refused, and so is a name whose first part is not the chart's. The
// entry "./" or the chart directory's own is allowed (skip is set for ".").
func entryName(raw string, chart string) (name string, skip bool, err error) {
	if raw == "" || strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, 0) {
		return "", false, errors.New("an entry name that is not allowed")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", false, errors.New("an entry name with a .. part")
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", true, nil
	}
	if first, _, _ := strings.Cut(cleaned, "/"); first != chart {
		return "", false, errors.New("an entry outside the chart directory")
	}
	return cleaned, false, nil
}
