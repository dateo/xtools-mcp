// Command stripsplit is installed in the image as llvm-objcopy, in front of
// the Swift toolchain's /usr/bin/llvm-objcopy.
//
// xtool emulates Apple's strip with llvm-objcopy run as "strip". Xcode's
// build settings strip app extensions with -x -T, and llvm-objcopy given both
// at once renumbers the symbol table but not the indirect symbol table. The
// binary is then broken, and the install step's next strip crashes on it.
// Either flag alone is fine, so stripsplit runs such a strip as two passes.
// Every other call goes to llvm-objcopy unchanged.
//
// TODO: delete stripsplit (and its COPY lines in Dockerfile and
// Dockerfile.local-xtool) once xtool 2.0.0-beta.3 is out, if a release
// build of an app with extensions then succeeds without it. Upstream:
// https://github.com/xtool-org/xtool/issues/497 (fixed by darwin-tools 1.3.0).
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
)

const real = "/usr/bin/llvm-objcopy"

func main() {
	name := filepath.Base(os.Args[0])
	args := os.Args[1:]
	first, second, ok := split(name, args)
	if !ok {
		if err := syscall.Exec(real, append([]string{os.Args[0]}, args...), os.Environ()); err != nil {
			fmt.Fprintln(os.Stderr, "stripsplit:", err)
			os.Exit(1)
		}
	}
	for _, a := range [][]string{first, second} {
		cmd := exec.Command(real, a...)
		cmd.Args[0] = name
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			if exit, isExit := err.(*exec.ExitError); isExit {
				os.Exit(exit.ExitCode())
			}
			fmt.Fprintln(os.Stderr, "stripsplit:", err)
			os.Exit(1)
		}
	}
}

// split returns the two passes for a strip with both -x and -T: the first
// without -T, the second -T alone on the first's output. ok is false for
// anything else, including flags it does not know, which run as given.
func split(name string, args []string) (first, second []string, ok bool) {
	if name != "strip" || !slices.Contains(args, "-x") || !slices.Contains(args, "-T") {
		return nil, nil, false
	}
	var files []string
	output := ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-o" && i+1 < len(args):
			output = args[i+1]
			i++
		case a == "-D" || a == "-S" || a == "-x" || a == "-T":
		case len(a) > 0 && a[0] == '-':
			return nil, nil, false
		default:
			files = append(files, a)
		}
	}
	if len(files) == 0 || (output != "" && len(files) != 1) {
		return nil, nil, false
	}
	first = slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "-T" })
	second = []string{"-T"}
	if output != "" {
		second = append(second, output)
	} else {
		second = append(second, files...)
	}
	return first, second, true
}
