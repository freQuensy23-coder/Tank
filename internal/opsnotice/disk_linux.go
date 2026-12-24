package opsnotice

import "syscall"

func diskSpace(path string) (space, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return space{}, err
	}
	unit := uint64(stat.Frsize)
	return space{free: stat.Bavail * unit, total: stat.Blocks * unit}, nil
}
