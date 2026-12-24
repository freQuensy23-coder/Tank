//go:build !linux

package opsnotice

import "syscall"

func diskSpace(path string) (space, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return space{}, err
	}
	unit := uint64(stat.Bsize)
	return space{free: uint64(stat.Bavail) * unit, total: uint64(stat.Blocks) * unit}, nil
}
