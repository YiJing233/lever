//go:build !darwin && !ios

package remoteproto

import "syscall"

func bindInterfaceControl(int) func(network, address string, c syscall.RawConn) error {
	return nil
}

// LANInterfaceIndices returns nil on platforms without Darwin IP_BOUND_IF fallback.
func LANInterfaceIndices(string) []int {
	return nil
}
