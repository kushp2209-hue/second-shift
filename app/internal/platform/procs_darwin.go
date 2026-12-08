//go:build darwin

package platform

import "secondshift/internal/core"

func listProcesses() ([]core.Proc, error) {
	out, err := run("/bin/ps", "-axww", "-o", "pid=,time=,args=")
	if err != nil {
		return nil, err
	}
	return ParsePs(out), nil
}
