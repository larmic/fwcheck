package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/larmic/fwcheck/internal/spec"
	"github.com/larmic/fwcheck/internal/specfile"
)

// specFile is the reviewed desired state that validate and plan read by default.
const specFile = "fwcheck.yaml"

// runValidate checks a desired state file and reports every problem as file:line: message.
func runValidate(args []string, con console) error {
	file, s, err := loadSpec("validate", args, con)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(con.Out, "%s: ok (%d networks, %d devices, %d expectations)\n",
		file, len(s.Networks), len(s.Devices), len(s.Expect))
	return err
}

// loadSpec reads and validates the desired state named in args (default fwcheck.yaml). Problems
// are printed as file:line: message and make it fail, so every command works on a valid file.
func loadSpec(cmd string, args []string, con console) (string, *spec.Spec, error) {
	file := specFile
	if len(args) == 1 {
		file = args[0]
	}

	data, err := fs.ReadFile(os.DirFS(filepath.Dir(file)), filepath.Base(file))
	if errors.Is(err, fs.ErrNotExist) && len(args) == 0 {
		return "", nil, fmt.Errorf("%s: %s not found; save a reviewed draft there or name a file: fwcheck %s <file>", cmd, file, cmd)
	}
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", cmd, err)
	}
	s, problems := specfile.Read(data)
	if problems == nil {
		problems = spec.Validate(s)
	}
	for _, p := range problems {
		location := file
		if p.Line > 0 {
			location = fmt.Sprintf("%s:%d", file, p.Line)
		}
		if _, err := fmt.Fprintf(con.Err, "%s: %s\n", location, p.Msg); err != nil {
			return "", nil, fmt.Errorf("%s: %w", cmd, err)
		}
	}
	if len(problems) > 0 {
		return "", nil, fmt.Errorf("%s: %s has %d problem(s)", cmd, file, len(problems))
	}
	return file, s, nil
}
