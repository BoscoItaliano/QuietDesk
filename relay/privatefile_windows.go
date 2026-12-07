package relay

import (
	"errors"
	"io"
	"os"
)

// ReadPrivateFile never follows a final symlink. Windows keeps file access in ACLs rather than
// mode bits, so who else may read the file is left to the directory it was placed in.
func ReadPrivateFile(path string, limit int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Size() > limit {
		return nil, errors.New("expected a bounded regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) {
		return nil, errors.New("private file identity changed")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("private file read failed or exceeded its bound")
	}
	return data, nil
}
