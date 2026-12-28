// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"errors"
	"fmt"
	"os/exec"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// BasePolicy reads and decodes the budget policy at base. If the policy file
// did not exist at base (for example, the commit introducing the budget), ok is
// false and note explains why exception-change comparison was skipped.
func BasePolicy(root, base, policyPath string, decode func([]byte) (Policy, error)) (Policy, bool, string, error) {
	check := testgit.Command(root, "cat-file", "-e", base+":"+policyPath)
	if err := check.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return Policy{}, false, fmt.Sprintf("policy %s did not exist at base %s", policyPath, base), nil
		}
		return Policy{}, false, "", fmt.Errorf("check base policy %s:%s: %w", base, policyPath, err)
	}
	raw, err := testgit.Command(root, "show", base+":"+policyPath).Output()
	if err != nil {
		return Policy{}, false, "", fmt.Errorf("read base policy %s:%s: %w", base, policyPath, err)
	}
	policy, err := decode(raw)
	if err != nil {
		return Policy{}, false, "", fmt.Errorf("decode base policy %s:%s: %w", base, policyPath, err)
	}
	return policy, true, "", nil
}
