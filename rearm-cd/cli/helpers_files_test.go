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

// Helpers of the tests that call the file functions of a deployment with a
// full path, as the tests of the agent's earlier versions did.

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

// setAppVersionAt is setChartAppVersion for a Chart.yaml given by its full path.
func setAppVersionAt(path string, version string) error {
	d, err := openDeployment(filepath.Dir(filepath.Dir(path)))
	if err != nil {
		return err
	}
	defer d.Close()
	return setChartAppVersion(d, filepath.Base(filepath.Dir(path))+"/"+filepath.Base(path), version)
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

func readLastVersionAt(path string) string {
	d, err := openDeployment(filepath.Dir(path))
	if err != nil {
		return noLastVersion
	}
	defer d.Close()
	if filepath.Base(path) != LastVersionFile {
		return noLastVersion
	}
	return readLastVersion(d)
}

func writeLastVersionAt(path string, version string) error {
	d, err := openDeployment(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return writeLastVersion(d, version)
}

func checkedRecordAt(path string, name DeploymentName) (ChartPart, bool) {
	d, err := openDeployment(filepath.Dir(path))
	if err != nil {
		return ChartPart{}, false
	}
	defer d.Close()
	return checkedRecord(d, name)
}

// copyPrevValuesAt copies the file src to dst as copyPrevValues does for
// values-diff.yaml and values-diff-prev.yaml, with the fallback text.
func copyPrevValuesAt(src string, dst string) error {
	d, err := openDeployment(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer d.Close()
	if err := copyFile(d, filepath.Base(src), filepath.Base(dst)); err == nil {
		return nil
	}
	return d.writeFile(filepath.Base(dst), []byte(noPrevValuesText), 0644)
}
