//go:build darwin && cgo

package platform

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>

static int ss_thermal_state(void) {
	return (int)[[NSProcessInfo processInfo] thermalState];
}
*/
import "C"

import "secondshift/internal/core"

// thermalState returns NSProcessInfo.thermalState:
// 0 nominal, 1 fair, 2 serious, 3 critical.
func thermalState() core.Thermal {
	v := int(C.ss_thermal_state())
	if v < 0 || v > 3 {
		return core.ThermalUnknown
	}
	return core.Thermal(v)
}
