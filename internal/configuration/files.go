package configuration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

// SafeFiles permits only direct application .conf files. root/verify are private
// test seams; operators cannot expand the allowlist via YAML or CLI arguments.
type SafeFiles struct {
	root   string
	verify func(context.Context, string) (State, error)
}

func (f SafeFiles) directory() (int, error) {
	root := f.root
	if root == "" {
		root = FileRoot
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(root, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			unix.Close(fd)
			return -1, errors.New("invalid file root")
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
	}
	return fd, nil
}

type fileSnapshot struct {
	data    []byte
	stat    unix.Stat_t
	present bool
}

func readAt(fd int, name string) (fileSnapshot, error) {
	var s fileSnapshot
	n, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	file := os.NewFile(uintptr(n), name)
	defer file.Close()
	if err = unix.Fstat(n, &s.stat); err != nil {
		return s, err
	}
	if s.stat.Mode&unix.S_IFMT != unix.S_IFREG || s.stat.Nlink != 1 {
		return s, errors.New("file must be regular, without symlinks or hard links")
	}
	if s.stat.Mode&07000 != 0 {
		return s, errors.New("special file permission bits refused")
	}
	s.data, err = io.ReadAll(io.LimitReader(file, MaxFileSize+1))
	if err != nil {
		return s, err
	}
	if len(s.data) > MaxFileSize {
		return s, errors.New("existing file exceeds 64KiB")
	}
	s.present = true
	return s, nil
}
func (s fileSnapshot) state() State {
	state := State{Present: Bool(s.present)}
	if s.present {
		state.Checksum = Digest(string(s.data))
	}
	return state
}
func (f SafeFiles) Inspect(ctx context.Context, path string) (State, error) {
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	if err := ValidateFilePath(path); err != nil {
		return State{}, err
	}
	fd, err := f.directory()
	if errors.Is(err, unix.ENOENT) {
		return State{Present: Bool(false)}, nil
	}
	if err != nil {
		return State{}, err
	}
	defer unix.Close(fd)
	snapshot, err := readAt(fd, filepath.Base(path))
	if err != nil {
		return State{}, err
	}
	if err = ctx.Err(); err != nil {
		return State{}, err
	}
	return snapshot.state(), nil
}

var operationID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// writeNew never follows/replaces an existing name, including backups and temps.
func writeNew(fd int, name string, data []byte, original *unix.Stat_t) error {
	n, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(n), name)
	_, err = file.Write(data)
	if err == nil && original != nil {
		var current unix.Stat_t
		err = unix.Fstat(n, &current)
		if err == nil && (current.Uid != original.Uid || current.Gid != original.Gid) {
			err = unix.Fchown(n, int(original.Uid), int(original.Gid))
		}
		if err == nil {
			err = unix.Fchmod(n, original.Mode&0777)
		}
	}
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

func (f SafeFiles) Apply(ctx context.Context, r Resource, before State, id string) (effect Effect, retErr error) {
	if err := ValidateFilePath(r.Name); err != nil {
		return effect, err
	}
	if !operationID.MatchString(id) || r.Content == nil || len(*r.Content) > MaxFileSize || Digest(*r.Content) != r.Desired.Checksum {
		return effect, errors.New("invalid file operation/content checksum")
	}
	if err := ctx.Err(); err != nil {
		return effect, err
	}
	fd, err := f.directory()
	if err != nil {
		return effect, fmt.Errorf("permitted parent must already exist (no automatic directory creation): %w", err)
	}
	defer unix.Close(fd)
	name := filepath.Base(r.Name)
	original, err := readAt(fd, name)
	if err != nil {
		return effect, err
	}
	if !sameState(before, original.state()) {
		return effect, errors.New("file changed since inspection; refusing write")
	}
	if original.present {
		if err = unix.Mkdirat(fd, ".infraops-backups", 0700); err != nil && !errors.Is(err, unix.EEXIST) {
			return effect, err
		}
		backupFD, err := unix.Openat(fd, ".infraops-backups", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return effect, err
		}
		defer unix.Close(backupFD)
		var directory unix.Stat_t
		if err = unix.Fstat(backupFD, &directory); err != nil {
			return effect, err
		}
		if directory.Mode&0077 != 0 || directory.Uid != uint32(os.Geteuid()) {
			return effect, errors.New("backup directory must be private and owned by execution identity")
		}
		backupName := name + "." + id + ".bak"
		// Backup stays 0600, independently of the original's read permissions.
		if err = writeNew(backupFD, backupName, original.data, nil); err != nil {
			return effect, fmt.Errorf("exclusive backup creation failed; file unchanged: %w", err)
		}
		root := f.root
		if root == "" {
			root = FileRoot
		}
		effect.BackupPath = filepath.Join(root, ".infraops-backups", backupName)
		if err = unix.Fsync(backupFD); err != nil {
			return effect, err
		}
		if err = unix.Fsync(fd); err != nil {
			return effect, err
		}
	}
	temp := ".infraops-" + id + ".tmp"
	var metadata *unix.Stat_t
	if original.present {
		metadata = &original.stat
	}
	if err = writeNew(fd, temp, []byte(*r.Content), metadata); err != nil {
		return effect, err
	}
	defer unix.Unlinkat(fd, temp, 0)
	if err = ctx.Err(); err != nil {
		return effect, err
	}
	latest, err := readAt(fd, name)
	if err != nil {
		return effect, err
	}
	if !sameState(original.state(), latest.state()) || original.present && (original.stat.Ino != latest.stat.Ino || original.stat.Dev != latest.stat.Dev) {
		return effect, errors.New("file changed before atomic replacement")
	}
	if err = unix.Renameat(fd, temp, fd, name); err != nil {
		return effect, err
	}
	verify := f.verify
	if verify == nil {
		verify = f.Inspect
	}
	syncErr := unix.Fsync(fd)
	actual, verifyErr := verify(ctx, r.Name)
	if verifyErr == nil && !Compliant(r.Desired, actual) {
		verifyErr = errors.New("file checksum verification failed")
	}
	retErr = errors.Join(syncErr, verifyErr)
	if retErr == nil {
		return effect, nil
	}
	// Rollback uses the held directory descriptor and original bytes, not a path
	// dereference through a potentially replaced backup. It is never automatic
	// rollback of packages/services, only this narrowly scoped file replacement.
	rollbackErr := func() error {
		if !original.present {
			return unix.Unlinkat(fd, name, 0)
		}
		rollbackTemp := ".infraops-" + id + ".rollback"
		if err := writeNew(fd, rollbackTemp, original.data, &original.stat); err != nil {
			return err
		}
		defer unix.Unlinkat(fd, rollbackTemp, 0)
		return unix.Renameat(fd, rollbackTemp, fd, name)
	}()
	rollbackErr = errors.Join(rollbackErr, unix.Fsync(fd))
	if rollbackErr == nil {
		restored, err := readAt(fd, name)
		rollbackErr = err
		if err == nil && !sameState(original.state(), restored.state()) {
			rollbackErr = errors.New("rollback verification failed")
		}
	}
	effect.Rollback = "restored_previous_state"
	if rollbackErr != nil {
		effect.Rollback = "failed"
		retErr = errors.Join(retErr, fmt.Errorf("file rollback: %w", rollbackErr))
	}
	return effect, retErr
}
