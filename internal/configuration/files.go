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

	"github.com/example/infraops/internal/patching"
	"golang.org/x/sys/unix"
)

// SafeFiles permits only direct application .conf files. root/verify are private
// test seams; operators cannot expand the allowlist via YAML or CLI arguments.
type SafeFiles struct {
	root   string
	verify func(context.Context, string) (State, error)
	ops    *fileOps // private, per-instance fault-injection seam; no global hooks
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

type temporaryFile interface {
	Write([]byte) (int, error)
	Fd() uintptr
	Sync() error
	Close() error
}

// Tests copy defaultFileOps and replace only the operation being faulted. All
// paths still operate on private temporary directories and held directory FDs.
type fileOps struct {
	create   func(int, string) (temporaryFile, error)
	metadata func(temporaryFile, *unix.Stat_t) error
	suffix   func() (string, error)
	publish  func(int, string, int, string) error
	replace  func(int, string, int, string) error
	unlink   func(int, string) error
	syncDir  func(int) error
}

func defaultFileOps() fileOps {
	return fileOps{
		create: func(fd int, name string) (temporaryFile, error) {
			n, err := unix.Openat(fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
			if err != nil {
				return nil, err
			}
			return os.NewFile(uintptr(n), name), nil
		},
		metadata: setFileMetadata,
		suffix:   patching.NewID,
		publish: func(oldFD int, oldName string, newFD int, newName string) error {
			// No check-then-rename or replacing fallback: an existing regular file,
			// symlink or directory must remain untouched, even during a race.
			return unix.Renameat2(oldFD, oldName, newFD, newName, unix.RENAME_NOREPLACE)
		},
		replace: unix.Renameat,
		unlink:  func(fd int, name string) error { return unix.Unlinkat(fd, name, 0) },
		syncDir: unix.Fsync,
	}
}

func setFileMetadata(file temporaryFile, original *unix.Stat_t) error {
	n := int(file.Fd())
	mode := uint32(0600)
	if original != nil {
		var current unix.Stat_t
		if err := unix.Fstat(n, &current); err != nil {
			return err
		}
		if current.Uid != original.Uid || current.Gid != original.Gid {
			if err := unix.Fchown(n, int(original.Uid), int(original.Gid)); err != nil {
				return err
			}
		}
		mode = original.Mode & 0777
	}
	// Chown precedes chmod; new files/backups explicitly receive 0600 even if
	// the process umask initially removed permission bits during creation.
	return unix.Fchmod(n, mode)
}

// A stagedFile owns only a name successfully created by this operation. A
// successful rename clears name, so deferred cleanup cannot unlink a reused name.
type stagedFile struct {
	fd   int
	name string
	ops  fileOps
}

func (s *stagedFile) cleanup() error {
	if s.name == "" {
		return nil
	}
	if err := s.ops.unlink(s.fd, s.name); err != nil {
		if errors.Is(err, unix.ENOENT) {
			s.name = ""
			return nil
		}
		return fmt.Errorf("remove owned temporary file %s: %w", s.name, err)
	}
	s.name = ""
	if err := s.ops.syncDir(s.fd); err != nil {
		return fmt.Errorf("sync temporary-file cleanup: %w", err)
	}
	return nil
}

// writeNew prepares a unique same-directory file, never its final backup name.
// Ownership transfers to the caller only after write, metadata, sync AND close.
func writeNew(fd int, prefix string, data []byte, original *unix.Stat_t, ops fileOps) (staged *stagedFile, retErr error) {
	var file temporaryFile
	var name string
	for attempt := 0; attempt < 8; attempt++ {
		suffix, err := ops.suffix()
		if err != nil {
			return nil, err
		}
		if !operationID.MatchString(suffix) {
			return nil, errors.New("invalid temporary-file suffix")
		}
		name = prefix + "-" + suffix + ".tmp"
		file, err = ops.create(fd, name)
		if errors.Is(err, unix.EEXIST) {
			continue
		} // never own or remove collisions
		if err != nil {
			return nil, err
		}
		break
	}
	if file == nil {
		return nil, fmt.Errorf("unique temporary-file creation exhausted: %w", unix.EEXIST)
	}
	owned := &stagedFile{fd: fd, name: name, ops: ops}
	defer func() {
		retErr = errors.Join(retErr, file.Close()) // exactly one close, even on error
		if retErr != nil {
			retErr = errors.Join(retErr, owned.cleanup())
			staged = nil
		}
	}()
	n, err := file.Write(data)
	if err != nil {
		return nil, err
	}
	if n != len(data) {
		return nil, io.ErrShortWrite
	}
	if err := ops.metadata(file, original); err != nil {
		return nil, err
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}
	return owned, nil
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
	ops := defaultFileOps()
	if f.ops != nil {
		ops = *f.ops
	}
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
		backup, err := writeNew(backupFD, ".infraops-"+id+"-backup", original.data, nil, ops)
		if err != nil {
			return effect, fmt.Errorf("prepare backup; file unchanged: %w", err)
		}
		defer func() { retErr = errors.Join(retErr, backup.cleanup()) }()
		if err = ops.publish(backupFD, backup.name, backupFD, backupName); err != nil {
			return effect, fmt.Errorf("exclusive backup publication failed; file unchanged: %w", err)
		}
		backup.name = "" // now a complete, published backup; never clean the final name
		root := f.root
		if root == "" {
			root = FileRoot
		}
		effect.BackupPath = filepath.Join(root, ".infraops-backups", backupName)
		if err = ops.syncDir(backupFD); err != nil {
			return effect, err
		}
		if err = ops.syncDir(fd); err != nil {
			return effect, err
		}
	}
	var metadata *unix.Stat_t
	if original.present {
		metadata = &original.stat
	}
	temp, err := writeNew(fd, ".infraops-"+id+"-config", []byte(*r.Content), metadata, ops)
	if err != nil {
		return effect, err
	}
	defer func() { retErr = errors.Join(retErr, temp.cleanup()) }()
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
	if err = ops.replace(fd, temp.name, fd, name); err != nil {
		return effect, err
	}
	temp.name = ""
	verify := f.verify
	if verify == nil {
		verify = f.Inspect
	}
	syncErr := ops.syncDir(fd)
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
	rollbackErr := func() (retErr error) {
		if !original.present {
			return ops.unlink(fd, name)
		}
		rollbackTemp, err := writeNew(fd, ".infraops-"+id+"-rollback", original.data, &original.stat, ops)
		if err != nil {
			return err
		}
		defer func() { retErr = errors.Join(retErr, rollbackTemp.cleanup()) }()
		if err = ops.replace(fd, rollbackTemp.name, fd, name); err != nil {
			return err
		}
		rollbackTemp.name = ""
		return nil
	}()
	rollbackErr = errors.Join(rollbackErr, ops.syncDir(fd))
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
