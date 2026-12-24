// Package all registers every compiled-in USB gaming peripheral module with
// ggez's peripheral registry via blank imports.
//
// To add support for a new peripheral, implement peripheral.Module in
// internal/modules/<name> and add one blank import line below.
package all

import (
	_ "github.com/sourcekris/ggez/internal/modules/apexpro"
	_ "github.com/sourcekris/ggez/internal/modules/barracuda"
	_ "github.com/sourcekris/ggez/internal/modules/logitech"
	_ "github.com/sourcekris/ggez/internal/modules/razer"
)
