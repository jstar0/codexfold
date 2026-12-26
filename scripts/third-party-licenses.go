//go:build ignore

// Collect the licenses of every library that ends up in a released program.
//
//	go run scripts/third-party-licenses.go THIRD_PARTY_LICENSES.txt
//	go run scripts/third-party-licenses.go -check THIRD_PARTY_LICENSES.txt PROGRAM...
//
// The first form writes the file that every release archive carries. The second
// reads the list of libraries that Go stores in a built program and fails when
// the file leaves one out.
package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The programs in .goreleaser.yaml. Listing packages needs no compiler for them.
var targets = []struct{ os, cgo, program string }{
	{"darwin", "0", "./cmd/codexfold"},
	{"windows", "0", "./cmd/codexfold"},
	{"linux", "1", "./cmd/codexfold"},
	{"linux", "0", "./cmd/codexfold-app"},
	{"windows", "0", "./cmd/codexfold-service"},
	{"windows", "0", "./cmd/codexfold-app"},
	{"windows", "0", "./cmd/codexfold-setup"},
}

// Code that a library copied in without the license text that belongs to it.
var bundled = map[string]string{"github.com/DataDog/zstd": "scripts/licenses/zstd.txt"}

var licenseName = regexp.MustCompile(`(?i)^(licen[sc]e|copying|copyright|notice|patents)([-._].*)?$|-licen[sc]e(\.(txt|md))?$`)

const rule = "================================================================================"

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) > 2 && args[0] == "-check":
		err = check(args[1], args[2:])
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		err = write(args[0])
	default:
		err = errors.New("usage: third-party-licenses.go OUTPUT | -check FILE PROGRAM...")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "third-party-licenses:", err)
		os.Exit(1)
	}
}

func write(output string) error {
	files := map[string]map[string]string{} // "path version" -> license file -> its name in the library
	for _, target := range targets {
		for _, arch := range []string{"amd64", "arm64"} {
			if err := collect(files, target.os, arch, target.cgo, target.program); err != nil {
				return err
			}
		}
	}

	var out bytes.Buffer
	fmt.Fprintf(&out, "CodexFold itself is under the Apache License 2.0; see LICENSE.\n\nIts programs also contain the libraries below. Which ones depends on the system.\n")
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if len(files[name]) == 0 {
			return fmt.Errorf("%s has no license file", name)
		}
		if err := section(&out, name, files[name]); err != nil {
			return err
		}
	}
	standard, err := goLicenses()
	if err != nil {
		return err
	}
	if err := section(&out, "Go standard library and runtime", standard); err != nil {
		return err
	}
	return os.WriteFile(output, out.Bytes(), 0o644)
}

// collect finds the license files beside every package of a program and in the
// folders above it, because a library may contain code with its own license.
func collect(files map[string]map[string]string, goos, goarch, cgo, program string) error {
	list := exec.Command("go", "list", "-deps", "-f",
		"{{with .Module}}{{if not .Main}}{{$.Dir}}\t{{.Dir}}\t{{.Path}}\t{{.Version}}{{end}}{{end}}", program)
	list.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED="+cgo)
	list.Stderr = os.Stderr
	packages, err := list.Output()
	if err != nil {
		return fmt.Errorf("list packages for %s/%s: %w", goos, goarch, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(packages)), "\n") {
		if line == "" {
			continue
		}
		field := strings.Split(line, "\t")
		dir, root, path, version := field[0], field[1], field[2], field[3]
		found := files[path+" "+version]
		if found == nil {
			found = map[string]string{}
			files[path+" "+version] = found
		}
		for {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				if entry.Type().IsRegular() && licenseName.MatchString(entry.Name()) && filepath.Ext(entry.Name()) != ".go" {
					file := filepath.Join(dir, entry.Name())
					if found[file], err = filepath.Rel(root, file); err != nil {
						return err
					}
				}
			}
			if dir == root {
				break
			}
			dir = filepath.Dir(dir)
		}
		if extra := bundled[path]; extra != "" && len(found) > 0 {
			found[extra] = filepath.Base(extra)
		}
	}
	return nil
}

// goLicenses looks one folder up too, where Homebrew puts them.
func goLicenses() (map[string]string, error) {
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(string(root))
	found := map[string]string{}
	for _, name := range []string{"LICENSE", "PATENTS"} {
		for _, path := range []string{filepath.Join(dir, name), filepath.Join(dir, "..", name)} {
			if _, err := os.Stat(path); err == nil {
				found[path] = name
				break
			}
		}
		if name == "LICENSE" && len(found) == 0 {
			return nil, fmt.Errorf("the Go license is not in %s", dir)
		}
	}
	return found, nil
}

func section(out *bytes.Buffer, name string, files map[string]string) error {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	fmt.Fprintf(out, "\n%s\n%s\n%s\n", rule, name, rule)
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		text = bytes.TrimSpace(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")))
		if len(text) == 0 {
			return fmt.Errorf("%s: %s is empty", name, files[path])
		}
		fmt.Fprintf(out, "\n[%s]\n\n%s\n", filepath.ToSlash(files[path]), text)
	}
	return nil
}

func check(file string, programs []string) error {
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	for _, program := range programs {
		info, err := buildinfo.ReadFile(program)
		if err != nil {
			return err
		}
		if len(info.Deps) == 0 {
			return fmt.Errorf("%s names no libraries", program)
		}
		for _, library := range info.Deps {
			if library.Replace != nil {
				library = library.Replace
			}
			if !bytes.Contains(text, []byte("\n"+library.Path+" "+library.Version+"\n")) {
				return fmt.Errorf("%s contains %s %s, which %s leaves out", program, library.Path, library.Version, file)
			}
		}
		fmt.Printf("%s: licenses of all %d libraries are there\n", program, len(info.Deps))
	}
	return nil
}
