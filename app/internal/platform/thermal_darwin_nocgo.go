//go:build darwin && !cgo

package platform

import "secondshift/internal/core"

// Without cgo there is no way to ask Foundation; release builds use cgo.
func thermalState() core.Thermal { return core.ThermalUnknown }
