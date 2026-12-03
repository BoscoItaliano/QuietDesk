package backup

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

type manifest struct {
	Source    string   `json:"source"`
	ExpiresAt int64    `json:"expiresAt"`
	Digest    [32]byte `json:"sha256"`
}

func archive(ctx context.Context, writer *tar.Writer, dir *os.File, prefix string, dev int32) error {
	for {
		entries, err := dir.ReadDir(64)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name := filepath.Join(prefix, entry.Name())
			if err := archiveEntry(ctx, writer, dir, entry.Name(), name, dev); err != nil {
				return err
			}
		}
		switch err {
		case io.EOF:
			return nil
		case nil:
		default:
			return err
		}
	}
}

func archiveEntry(ctx context.Context, writer *tar.Writer, dir *os.File, entry, name string, dev int32) error {
	parent := int(dir.Fd())
	var expected unix.Stat_t
	if err := unix.Fstatat(parent, entry, &expected, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	kind := expected.Mode & unix.S_IFMT
	if expected.Dev != dev || expected.Flags&unix.SF_DATALESS != 0 || (kind != unix.S_IFDIR && (kind != unix.S_IFREG || expected.Nlink != 1)) {
		return fmt.Errorf("unsupported source entry %q", name)
	}
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if kind == unix.S_IFDIR {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(parent, entry, flags, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), entry)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if stat := info.Sys().(*syscall.Stat_t); stat.Dev != expected.Dev || stat.Ino != expected.Ino || stat.Nlink != expected.Nlink {
		return fmt.Errorf("source entry changed before reading %q", name)
	}
	if info.IsDir() {
		return archive(ctx, writer, file, name, dev)
	}
	header := &tar.Header{Name: name, Mode: 0600, Size: info.Size(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := writer.WriteHeader(header); err != nil {
		return err
	}
	if _, err := io.CopyN(writer, contextReader{ctx, file}, header.Size); err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return fmt.Errorf("source changed while reading %q", name)
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func writeSnapshot(ctx context.Context, root *os.Root, id, source string, expiresAt int64, publish func(int64) error) error {
	sourceDir, err := openLocalDir(source)
	if err != nil {
		return err
	}
	defer sourceDir.Close()
	info, err := sourceDir.Stat()
	if err != nil {
		return err
	}
	temp := ".pending-" + id
	if err := root.Mkdir(temp, 0700); err != nil {
		return err
	}
	defer root.RemoveAll(temp)
	f, err := root.OpenFile(filepath.Join(temp, "files.tar"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	writer := tar.NewWriter(io.MultiWriter(f, digest))
	err = archive(ctx, writer, sourceDir, "", info.Sys().(*syscall.Stat_t).Dev)
	if err = errors.Join(err, writer.Close(), f.Sync(), f.Close()); err != nil {
		return err
	}
	m := manifest{Source: source, ExpiresAt: expiresAt}
	copy(m.Digest[:], digest.Sum(nil))
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	meta, err := root.OpenFile(filepath.Join(temp, "manifest.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = meta.Write(data)
	if err = errors.Join(err, meta.Sync(), meta.Close()); err != nil {
		return err
	}
	staged, err := root.Open(temp)
	if err != nil {
		return err
	}
	if err = errors.Join(staged.Sync(), staged.Close()); err != nil {
		return err
	}
	parent, err := root.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := publish(expiresAt); err != nil {
		return err
	}
	fd := int(parent.Fd())
	return unix.RenameatxNp(fd, temp, fd, id, unix.RENAME_EXCL)
}

func restore(ctx context.Context, root *os.Root, id, selected, destination string, now int64, publish func(int64) error) error {
	snapshot, err := root.OpenRoot(id)
	if err != nil {
		return err
	}
	defer snapshot.Close()
	raw, err := snapshot.ReadFile("manifest.json")
	if err != nil {
		return err
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	if m.ExpiresAt <= now {
		return ErrExpired
	}
	parent := filepath.Dir(destination)
	foldedSource, foldedParent := strings.ToLower(m.Source), strings.ToLower(parent)
	if foldedParent == foldedSource || strings.HasPrefix(foldedParent, foldedSource+"/") {
		return errors.New("choose a new location outside the original source folder")
	}
	if _, err := os.Lstat(m.Source); err == nil {
		insideSource, err := withinDirectory(parent, m.Source)
		if err != nil {
			return err
		}
		if insideSource {
			return errors.New("choose a new location outside the original source folder")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	input, err := snapshot.Open("files.tar")
	if err != nil {
		return err
	}
	defer input.Close()
	dir, err := openLocalDir(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	fd, leaf := int(dir.Fd()), filepath.Base(destination)
	var existing unix.Stat_t
	switch err := unix.Fstatat(fd, leaf, &existing, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return fs.ErrExist
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	temp := ".quietdesk-restore-" + newID()
	if err := unix.Mkdirat(fd, temp, 0700); err != nil {
		return err
	}
	defer unix.Unlinkat(fd, temp, unix.AT_REMOVEDIR)
	stageFD, err := unix.Openat(fd, temp, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(stageFD)
	var staging unix.Stat_t
	if err := unix.Fstat(stageFD, &staging); err != nil ||
		staging.Uid != uint32(os.Geteuid()) || staging.Mode&0777 != 0700 {
		return errors.New("could not open a private restore staging folder")
	}
	const item = "file"
	fileFD, err := unix.Openat(stageFD, item, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(stageFD, item, 0)
	output := os.NewFile(uintptr(fileFD), temp)
	err = copyVerified(ctx, input, output, selected, m.Digest)
	if err == nil && os.Geteuid() == 0 {
		info, statErr := dir.Stat()
		if statErr != nil {
			err = statErr
		} else {
			owner := info.Sys().(*syscall.Stat_t)
			err = output.Chown(int(owner.Uid), int(owner.Gid))
		}
	}
	if err = errors.Join(err, output.Sync(), output.Close()); err != nil {
		return err
	}
	if err := publish(m.ExpiresAt); err != nil {
		return err
	}
	opened, err := dir.Stat()
	if err != nil {
		return err
	}
	current, err := os.Stat(parent)
	if err != nil || !os.SameFile(opened, current) {
		return errors.New("restore destination folder changed")
	}
	return unix.RenameatxNp(stageFD, item, fd, leaf, unix.RENAME_EXCL)
}

func copyVerified(ctx context.Context, input io.Reader, output io.Writer, selected string, expected [32]byte) error {
	digest := sha256.New()
	stream := io.TeeReader(contextReader{ctx, input}, digest)
	reader := tar.NewReader(stream)
	found := false
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if header.Name == selected {
			if found || header.Typeflag != tar.TypeReg {
				return errors.New("selected archive entry is ambiguous or unsupported")
			}
			if _, err := io.Copy(output, reader); err != nil {
				return err
			}
			found = true
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if !found {
		return errors.New("selected file is absent from snapshot")
	}
	var actual [32]byte
	copy(actual[:], digest.Sum(nil))
	if actual != expected {
		return errors.New("snapshot failed SHA-256 verification")
	}
	return nil
}
