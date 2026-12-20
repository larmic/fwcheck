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

// specFile is the reviewed desired state that validate checks by default.
const specFile = "fwcheck.yaml"

// runValidate checks a desired state file and reports every problem as file:line: message.
func runValidate(args []string, con console) error {
	file := specFile
	if len(args) == 1 {
		file = args[0]
	}

	data, err := fs.ReadFile(os.DirFS(filepath.Dir(file)), filepath.Base(file))
	if errors.Is(err, fs.ErrNotExist) && len(args) == 0 {
		return fmt.Errorf("validate: %s not found; create it from a draft (make spec) or name a file: fwcheck validate <file>", file)
	}
	if err != nil {
		return fmt.Errorf("validate: %w", err)
	}
	s, problems := specfile.Read(data)
	if problems == nil {
		problems = spec.Validate(s)
	}
	if len(problems) > 0 {
		for _, p := range problems {
			location := file
			if p.Line > 0 {
				location = fmt.Sprintf("%s:%d", file, p.Line)
			}
			if _, err := fmt.Fprintf(con.Err, "%s: %s\n", location, p.Msg); err != nil {
				return fmt.Errorf("validate: %w", err)
			}
		}
		return fmt.Errorf("validate: %s has %d problem(s)", file, len(problems))
	}
	_, err = fmt.Fprintf(con.Out, "%s: ok (%d networks, %d devices, %d expectations)\n",
		file, len(s.Networks), len(s.Devices), len(s.Expect))
	return err
}
