// Package rules embeds the bundled thinmint YAML rules.
package rules

import _ "embed"

// CoreYAML holds the bundled T405 and T409 rules.
//
//go:embed core.yaml
var CoreYAML []byte
