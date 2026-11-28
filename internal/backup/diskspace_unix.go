//go:build unix

package backup

import "golang.org/x/sys/unix"

// diskFree возвращает число байт, доступных для записи на диске, содержащем path.
func diskFree(path string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
