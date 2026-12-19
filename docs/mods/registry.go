// Package modregistry shares the reviewed website catalog with the Web Console.
package modregistry

import _ "embed"

//go:embed registry.json
var JSON string
