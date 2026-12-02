//go:build !unix

package tripwire

// fileID identifies a directory by its fully resolved path where the
// platform has no device/inode pair.
type fileID struct {
	path string
}

func identify(path string) (fileID, error) {
	full, err := resolveRealPath(path)
	if err != nil {
		return fileID{}, err
	}
	return fileID{path: full}, nil
}
