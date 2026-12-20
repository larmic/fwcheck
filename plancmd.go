package main

import (
	"fmt"

	"github.com/larmic/fwcheck/internal/plan"
)

// runPlan prints the tests a desired state results in. Conflicting lines make it fail.
func runPlan(args []string, con console) error {
	file, s, err := loadSpec("plan", args, con)
	if err != nil {
		return err
	}
	p := plan.Build(s)
	if _, err := fmt.Fprintf(con.Out, "%s: ", file); err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	if err := plan.Write(con.Out, p); err != nil {
		return fmt.Errorf("plan: %w", err)
	}
	if len(p.Conflicts) > 0 {
		return fmt.Errorf("plan: %s has %d conflict(s)", file, len(p.Conflicts))
	}
	return nil
}
