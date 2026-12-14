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

// The image build runs "go test" as root (Dockerfile, the build stage), and
// root does not obey permission bits, so the tests that depend on them skip
// there. As root, TestMain therefore runs the tests of this package a second
// time as an ordinary user, so the build runs those tests too.

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// ordinaryUser is the user and group id of "nobody".
const ordinaryUser = 65534

// runAsOrdinaryUser starts this test binary again as an ordinary user, with the
// same test flags, and gives its exit code. The user gets its own copy of the
// binary and of the module (the guard tests read the sources), because the
// build's directories may be closed to it.
func runAsOrdinaryUser() int {
	code, err := startAsOrdinaryUser()
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: the tests could not be run as an ordinary user:", err)
		return 1
	}
	return code
}

func startAsOrdinaryUser() (int, error) {
	wd, err := os.Getwd()
	if err != nil {
		return 0, err
	}
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	module := filepath.Dir(wd)
	top, err := os.MkdirTemp("", "rearm-cd-ordinary-user-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(top)
	copied := filepath.Join(top, "module")
	if err := os.CopyFS(copied, os.DirFS(module)); err != nil {
		return 0, err
	}
	binary := filepath.Join(top, "tests.test")
	if err := copyTestBinary(self, binary); err != nil {
		return 0, err
	}
	for _, dir := range []string{"tmp", "home"} {
		if err := os.Mkdir(filepath.Join(top, dir), 0700); err != nil {
			return 0, err
		}
	}
	err = filepath.WalkDir(top, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, ordinaryUser, ordinaryUser)
	})
	if err != nil {
		return 0, err
	}

	var args []string
	for _, a := range os.Args[1:] {
		// The go command's log of the files a test opens is a file of root's.
		if !strings.HasPrefix(a, "-test.testlogfile=") {
			args = append(args, a)
		}
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = filepath.Join(copied, filepath.Base(wd))
	cmd.Env = append(os.Environ(), "HOME="+filepath.Join(top, "home"), "TMPDIR="+filepath.Join(top, "tmp"))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: ordinaryUser, Gid: ordinaryUser}}
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			fmt.Fprintln(os.Stderr, "FAIL: the tests run as an ordinary user failed")
			return exit.ExitCode(), nil
		}
		return 0, err
	}
	return 0, nil
}

func copyTestBinary(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
