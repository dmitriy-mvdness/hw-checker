//go:build !windows && !unix

package backup

func diskFree(string) (uint64, error) {
	return 0, errDiskFreeUnsupported
}
