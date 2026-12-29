//go:build darwin || linux

package checks

import "syscall"

// freeDisk is how many bytes a normal user can still write to the disk of dir.
func freeDisk(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}
