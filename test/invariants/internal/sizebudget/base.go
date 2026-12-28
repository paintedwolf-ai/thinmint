// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0
//
// Ported from paintedwolf-code revision 945d18e78ac0dd24ef59f8f4ca5d01b345c9735b.

package sizebudget

import (
	"bytes"
	"fmt"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// BasePolicy reads and decodes the budget policy at base. If the policy file
// did not exist at base (for example, the commit introducing the budget), ok is
// false and note explains why exception-change comparison was skipped. Command
// and revision lookup failures are returned as errors rather than treated as
// an absent policy.
func BasePolicy(root, base, policyPath string, decode func([]byte) (Policy, error)) (Policy, bool, string, error) {
	out, err := testgit.Command(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"ls-tree", "-z", "--full-tree", base+"^{commit}", "--", policyPath).Output()
	if err != nil {
		return Policy{}, false, "", fmt.Errorf("check base policy %s:%s: %w", base, policyPath, err)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return Policy{}, false, fmt.Sprintf("policy %s did not exist at base %s", policyPath, base), nil
	}
	raw, err := testgit.Command(root, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"show", base+"^{commit}:"+policyPath).Output()
	if err != nil {
		return Policy{}, false, "", fmt.Errorf("read base policy %s:%s: %w", base, policyPath, err)
	}
	policy, err := decode(raw)
	if err != nil {
		return Policy{}, false, "", fmt.Errorf("decode base policy %s:%s: %w", base, policyPath, err)
	}
	return policy, true, "", nil
}
