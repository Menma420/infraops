package configuration

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

type faultyTemporary struct {
	temporaryFile
	write func([]byte) (int, error)
	sync  func() error
	close func() error
}

func (f faultyTemporary) Write(b []byte) (int, error) {
	if f.write != nil {
		return f.write(b)
	}
	return f.temporaryFile.Write(b)
}
func (f faultyTemporary) Sync() error {
	if f.sync != nil {
		return f.sync()
	}
	return f.temporaryFile.Sync()
}
func (f faultyTemporary) Close() error {
	if f.close != nil {
		return f.close()
	}
	return f.temporaryFile.Close()
}

// Faults happen after a real O_EXCL create in t.TempDir, never under /etc.
func injectPreparationFault(t *testing.T, ops *fileOps, role, stage string, failure error) *int {
	t.Helper()
	create := ops.create
	metadata := ops.metadata
	closes := new(int)
	failedFD := uintptr(^uint(0))
	ops.create = func(fd int, name string) (temporaryFile, error) {
		file, err := create(fd, name)
		if err != nil || !strings.Contains(name, role) {
			return file, err
		}
		failedFD = file.Fd()
		fault := faultyTemporary{temporaryFile: file}
		fault.close = func() error {
			*closes = *closes + 1
			closeErr := file.Close()
			if stage == "close" {
				return errors.Join(closeErr, failure)
			}
			return closeErr
		}
		switch stage {
		case "after_create":
			fault.write = func(b []byte) (int, error) {
				var stat unix.Stat_t
				if err := unix.Fstatat(fd, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil || stat.Size != 0 {
					t.Errorf("staging file not exclusively created before failure: %+v %v", stat, err)
				}
				return 0, failure
			}
		case "write", "short_write":
			fault.write = func(b []byte) (int, error) {
				n, err := file.Write(b[:len(b)/2])
				if err != nil {
					return n, err
				}
				if stage == "short_write" {
					return n, nil
				}
				return n, failure
			}
		case "sync":
			fault.sync = func() error { return failure }
		}
		return fault, nil
	}
	ops.metadata = func(file temporaryFile, original *unix.Stat_t) error {
		if err := metadata(file, original); err != nil {
			return err
		}
		if file.Fd() == failedFD && stage == "metadata" {
			return failure
		}
		return nil
	}
	return closes
}

func assertNoOwnedTemps(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), ".infraops-") && strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("leftover temporary file: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func assertContents(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s: got %q, %v; want %q", path, got, err, want)
	}
}
func failureFixture(t *testing.T, ops *fileOps) (SafeFiles, State, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "example.conf")
	if err := os.WriteFile(path, []byte("original bytes"), 0640); err != nil {
		t.Fatal(err)
	}
	f := SafeFiles{root: dir, ops: ops}
	before, err := f.Inspect(context.Background(), FileRoot+"/example.conf")
	if err != nil {
		t.Fatal(err)
	}
	return f, before, dir
}

func TestStagingPreparationFailuresNeverPublishOrLeak(t *testing.T) {
	for _, role := range []string{"backup", "config", "rollback"} {
		for _, stage := range []string{"after_create", "write", "short_write", "metadata", "sync", "close"} {
			t.Run(role+"/"+stage, func(t *testing.T) {
				failure := errors.New("injected " + stage + " failure")
				wantErr := failure
				if stage == "short_write" {
					wantErr = io.ErrShortWrite
				}
				ops := defaultFileOps()
				closes := injectPreparationFault(t, &ops, "-"+role+"-", stage, failure)
				f, before, dir := failureFixture(t, &ops)
				verificationErr := errors.New("injected content verification failure")
				if role == "rollback" {
					f.verify = func(context.Context, string) (State, error) { return State{}, verificationErr }
				}
				effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
				if !errors.Is(err, wantErr) || *closes != 1 {
					t.Fatalf("effect=%+v error=%v closes=%d", effect, err, *closes)
				}
				assertNoOwnedTemps(t, dir)
				backup := filepath.Join(dir, ".infraops-backups", "example.conf."+testID+".bak")
				if role == "backup" {
					if _, err := os.Lstat(backup); !os.IsNotExist(err) {
						t.Fatalf("partial final backup exists: %v", err)
					}
					if effect.BackupPath != "" {
						t.Fatal("failed preparation advertised published backup", effect)
					}
				} else {
					assertContents(t, backup, "original bytes")
				}
				if role == "rollback" {
					if effect.Rollback != "failed" || !errors.Is(err, verificationErr) {
						t.Fatal(effect, err)
					}
					assertContents(t, filepath.Join(dir, "example.conf"), "changed bytes")
				} else {
					assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
				}
			})
		}
	}
}

func TestBackupExclusivePublicationRaces(t *testing.T) {
	for _, kind := range []string{"regular", "symlink", "directory"} {
		t.Run(kind, func(t *testing.T) {
			ops := defaultFileOps()
			publish := ops.publish
			f, before, dir := failureFixture(t, &ops)
			final := filepath.Join(dir, ".infraops-backups", "example.conf."+testID+".bak")
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("external bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			ops.publish = func(oldFD int, oldName string, newFD int, newName string) error {
				if oldFD != newFD {
					t.Error("backup publication crossed directories")
				}
				var err error
				switch kind {
				case "regular":
					err = os.WriteFile(final, []byte("pre-existing backup"), 0600)
				case "symlink":
					err = os.Symlink(outside, final)
				case "directory":
					err = os.Mkdir(final, 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
				return publish(oldFD, oldName, newFD, newName)
			}
			effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
			if !errors.Is(err, unix.EEXIST) || effect.BackupPath != "" {
				t.Fatal(effect, err)
			}
			assertNoOwnedTemps(t, dir)
			assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
			assertContents(t, outside, "external bytes")
			switch kind {
			case "regular":
				assertContents(t, final, "pre-existing backup")
			case "symlink":
				info, err := os.Lstat(final)
				if err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatal(info, err)
				}
			case "directory":
				info, err := os.Stat(final)
				if err != nil || !info.IsDir() {
					t.Fatal(info, err)
				}
			}
		})
	}
}

func TestBackupPublicationUnsupportedFailsClosed(t *testing.T) {
	for _, failure := range []error{unix.ENOSYS, unix.EOPNOTSUPP} {
		ops := defaultFileOps()
		ops.publish = func(int, string, int, string) error { return failure }
		f, before, dir := failureFixture(t, &ops)
		_, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		assertNoOwnedTemps(t, dir)
		assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
		entries, err := os.ReadDir(filepath.Join(dir, ".infraops-backups"))
		if err != nil || len(entries) != 0 {
			t.Fatal("unsupported publication left a backup", entries, err)
		}
	}
}

func TestTemporaryCollisionDoesNotRemovePreExistingNames(t *testing.T) {
	for _, symlink := range []bool{false, true} {
		dir := t.TempDir()
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer unix.Close(fd)
			ops := defaultFileOps()
			ops.suffix = func() (string, error) { return testID, nil }
			name := ".infraops-test-" + testID + ".tmp"
			path := filepath.Join(dir, name)
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("foreign file"), 0600); err != nil {
				t.Fatal(err)
			}
			if symlink {
				err = os.Symlink(outside, path)
			} else {
				err = os.WriteFile(path, []byte("foreign file"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			unlinks := 0
			ops.unlink = func(int, string) error { unlinks++; return errors.New("must not remove foreign file") }
			staged, err := writeNew(fd, ".infraops-test", []byte("new data"), nil, ops)
			if !errors.Is(err, unix.EEXIST) || staged != nil || unlinks != 0 {
				t.Fatal(staged, err, unlinks)
			}
			assertContents(t, path, "foreign file")
			assertContents(t, outside, "foreign file")
			if symlink {
				info, _ := os.Lstat(path)
				if info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("symlink replaced")
				}
			}
		}()
	}
}

func TestAtomicReplacementAndRollbackRenameFailuresCleanTemps(t *testing.T) {
	for _, role := range []string{"config", "rollback"} {
		t.Run(role, func(t *testing.T) {
			failure := errors.New("injected rename failure")
			ops := defaultFileOps()
			replace := ops.replace
			ops.replace = func(oldFD int, oldName string, newFD int, newName string) error {
				if oldFD != newFD {
					t.Error("replacement crossed directories")
				}
				if strings.Contains(oldName, "-"+role+"-") {
					return failure
				}
				return replace(oldFD, oldName, newFD, newName)
			}
			f, before, dir := failureFixture(t, &ops)
			verifyErr := errors.New("verification failed")
			if role == "rollback" {
				f.verify = func(context.Context, string) (State, error) { return State{}, verifyErr }
			}
			effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
			if !errors.Is(err, failure) {
				t.Fatal(effect, err)
			}
			assertNoOwnedTemps(t, dir)
			assertContents(t, effect.BackupPath, "original bytes")
			want := "original bytes"
			if role == "rollback" {
				want = "changed bytes"
				if effect.Rollback != "failed" || !errors.Is(err, verifyErr) {
					t.Fatal(effect, err)
				}
			}
			assertContents(t, filepath.Join(dir, "example.conf"), want)
		})
	}
}

func TestCancellationAfterPreparationCleansUnpublishedConfig(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := defaultFileOps()
	create := ops.create
	ops.create = func(fd int, name string) (temporaryFile, error) {
		file, err := create(fd, name)
		if err == nil && strings.Contains(name, "-config-") {
			cancel()
		}
		return file, err
	}
	f, before, dir := failureFixture(t, &ops)
	effect, err := f.Apply(ctx, fileResource("changed bytes"), before, testID)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(effect, err)
	}
	assertNoOwnedTemps(t, dir)
	assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
	assertContents(t, effect.BackupPath, "original bytes")
}

func TestPreparedBackupAndDirectorySyncOrder(t *testing.T) {
	ops := defaultFileOps()
	create, metadata, publish, replace, syncDir := ops.create, ops.metadata, ops.publish, ops.replace, ops.syncDir
	f, before, dir := failureFixture(t, &ops)
	events := []string{}
	ops.create = func(fd int, name string) (temporaryFile, error) {
		file, err := create(fd, name)
		if err != nil || !strings.Contains(name, "-backup-") {
			return file, err
		}
		return faultyTemporary{temporaryFile: file,
			write: func(b []byte) (int, error) { events = append(events, "write"); return file.Write(b) },
			sync:  func() error { events = append(events, "file_sync"); return file.Sync() },
			close: func() error { events = append(events, "close"); return file.Close() },
		}, nil
	}
	ops.metadata = func(file temporaryFile, original *unix.Stat_t) error {
		if original == nil {
			events = append(events, "metadata")
		}
		return metadata(file, original)
	}
	ops.publish = func(oldFD int, oldName string, newFD int, newName string) error {
		if !reflect.DeepEqual(events, []string{"write", "metadata", "file_sync", "close"}) {
			t.Fatal("backup published before preparation completed", events)
		}
		assertContents(t, filepath.Join(dir, ".infraops-backups", oldName), "original bytes")
		info, err := os.Stat(filepath.Join(dir, ".infraops-backups", oldName))
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
		events = append(events, "publish")
		return publish(oldFD, oldName, newFD, newName)
	}
	ops.syncDir = func(fd int) error { events = append(events, "directory_sync"); return syncDir(fd) }
	ops.replace = func(oldFD int, oldName string, newFD int, newName string) error {
		if oldFD != newFD {
			t.Fatal("not same-directory atomic replacement")
		}
		if !reflect.DeepEqual(events[4:], []string{"publish", "directory_sync", "directory_sync"}) {
			t.Fatal("directory syncs missing before replacement", events)
		}
		events = append(events, "replace")
		return replace(oldFD, oldName, newFD, newName)
	}
	var original unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "example.conf"), &original); err != nil {
		t.Fatal(err)
	}
	effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
	if err != nil {
		t.Fatal(effect, err)
	}
	if events[len(events)-1] != "directory_sync" {
		t.Fatal("replacement directory not synced", events)
	}
	assertContents(t, effect.BackupPath, "original bytes")
	assertNoOwnedTemps(t, dir)
	var result unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "example.conf"), &result); err != nil {
		t.Fatal(err)
	}
	if result.Uid != original.Uid || result.Gid != original.Gid || result.Mode&0777 != original.Mode&0777 {
		t.Fatal("ownership/group/permissions changed", original, result)
	}
}

func TestDirectorySyncFailuresRetainOnlyCompleteBackups(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		ops := defaultFileOps()
		syncDir := ops.syncDir
		calls := 0
		failure := errors.New("injected directory sync failure")
		ops.syncDir = func(fd int) error {
			calls++
			if calls == failAt {
				return failure
			}
			return syncDir(fd)
		}
		f, before, dir := failureFixture(t, &ops)
		effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
		if !errors.Is(err, failure) {
			t.Fatal(effect, err)
		}
		assertNoOwnedTemps(t, dir)
		assertContents(t, effect.BackupPath, "original bytes")
		assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
		if failAt == 3 && effect.Rollback != "restored_previous_state" {
			t.Fatal(effect)
		}
	}
}

func TestFailedBackupPreparationCanRetrySameOperation(t *testing.T) {
	ops := defaultFileOps()
	failure := errors.New("injected partial backup write")
	injectPreparationFault(t, &ops, "-backup-", "write", failure)
	f, before, dir := failureFixture(t, &ops)
	if _, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	assertNoOwnedTemps(t, dir)
	// Reuse the same operation ID: failed preparation must not reserve its .bak.
	f.ops = nil
	effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
	if err != nil {
		t.Fatal(effect, err)
	}
	assertContents(t, effect.BackupPath, "original bytes")
	assertContents(t, filepath.Join(dir, "example.conf"), "changed bytes")
	assertNoOwnedTemps(t, dir)
}

func TestRecheckFailureAfterPreparationCleansConfig(t *testing.T) {
	ops := defaultFileOps()
	create := ops.create
	f, before, dir := failureFixture(t, &ops)
	ops.create = func(fd int, name string) (temporaryFile, error) {
		file, err := create(fd, name)
		if err == nil && strings.Contains(name, "-config-") {
			if err := os.WriteFile(filepath.Join(dir, "example.conf"), []byte("external change"), 0640); err != nil {
				t.Fatal(err)
			}
		}
		return file, err
	}
	effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
	if err == nil || !strings.Contains(err.Error(), "file changed before atomic replacement") {
		t.Fatal(effect, err)
	}
	assertNoOwnedTemps(t, dir)
	assertContents(t, filepath.Join(dir, "example.conf"), "external change")
	assertContents(t, effect.BackupPath, "original bytes")
}

func TestCleanupDoesNotDeleteNamesReusedAfterRename(t *testing.T) {
	ops := defaultFileOps()
	publish, replace := ops.publish, ops.replace
	f, before, dir := failureFixture(t, &ops)
	reused := []string{}
	wrap := func(rename func(int, string, int, string) error) func(int, string, int, string) error {
		return func(oldFD int, oldName string, newFD int, newName string) error {
			if err := rename(oldFD, oldName, newFD, newName); err != nil {
				return err
			}
			parent := dir
			if strings.Contains(oldName, "-backup-") {
				parent = filepath.Join(dir, ".infraops-backups")
			}
			path := filepath.Join(parent, oldName)
			if err := os.WriteFile(path, []byte("belongs to another writer"), 0600); err != nil {
				t.Fatal(err)
			}
			reused = append(reused, path)
			return nil
		}
	}
	ops.publish = wrap(publish)
	ops.replace = wrap(replace)
	verifyErr := errors.New("force successful rollback")
	f.verify = func(context.Context, string) (State, error) { return State{}, verifyErr }
	effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
	if !errors.Is(err, verifyErr) || effect.Rollback != "restored_previous_state" || len(reused) != 3 {
		t.Fatal(effect, err, reused)
	}
	for _, path := range reused {
		assertContents(t, path, "belongs to another writer")
	}
	assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
	assertContents(t, effect.BackupPath, "original bytes")
	// These intentionally reused names are NOT owned leftovers and must remain.
}

func TestWriteAndCloseFailuresAreBothReported(t *testing.T) {
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	ops := defaultFileOps()
	create := ops.create
	writeErr, closeErr := errors.New("write failure"), errors.New("close failure")
	ops.create = func(fd int, name string) (temporaryFile, error) {
		file, err := create(fd, name)
		if err != nil {
			return file, err
		}
		return faultyTemporary{temporaryFile: file, write: func([]byte) (int, error) { return 0, writeErr }, close: func() error { return errors.Join(file.Close(), closeErr) }}, nil
	}
	staged, err := writeNew(fd, ".infraops-test", []byte("new bytes"), nil, ops)
	if staged != nil || !errors.Is(err, writeErr) || !errors.Is(err, closeErr) {
		t.Fatal(staged, err)
	}
	assertNoOwnedTemps(t, dir)
}

func TestCleanupSyncFailureIsReportedAfterRemovingTemp(t *testing.T) {
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	ops := defaultFileOps()
	writeErr, syncErr := errors.New("write failure"), errors.New("cleanup directory sync failure")
	injectPreparationFault(t, &ops, "-test-", "write", writeErr)
	ops.syncDir = func(int) error { return syncErr }
	staged, err := writeNew(fd, ".infraops-test", []byte("new bytes"), nil, ops)
	if staged != nil || !errors.Is(err, writeErr) || !errors.Is(err, syncErr) {
		t.Fatal(staged, err)
	}
	assertNoOwnedTemps(t, dir)
}

func TestSuccessfulRollbackPreservesOrdinaryMetadata(t *testing.T) {
	f, before, dir := failureFixture(t, nil)
	var original unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "example.conf"), &original); err != nil {
		t.Fatal(err)
	}
	verifyErr := errors.New("forced verification failure")
	f.verify = func(context.Context, string) (State, error) { return State{}, verifyErr }
	effect, err := f.Apply(context.Background(), fileResource("changed bytes"), before, testID)
	if !errors.Is(err, verifyErr) || effect.Rollback != "restored_previous_state" {
		t.Fatal(effect, err)
	}
	var restored unix.Stat_t
	if err := unix.Stat(filepath.Join(dir, "example.conf"), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Uid != original.Uid || restored.Gid != original.Gid || restored.Mode&0777 != original.Mode&0777 {
		t.Fatal("rollback metadata changed", original, restored)
	}
	assertContents(t, filepath.Join(dir, "example.conf"), "original bytes")
	info, err := os.Stat(effect.BackupPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	assertNoOwnedTemps(t, dir)
}

func TestCleanupUnlinkFailureIsNotHidden(t *testing.T) {
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	ops := defaultFileOps()
	writeErr, unlinkErr := errors.New("write failure"), errors.New("cleanup unlink refused")
	injectPreparationFault(t, &ops, "-test-", "write", writeErr)
	var ownedName string
	ops.unlink = func(fd int, name string) error { ownedName = name; return unlinkErr }
	staged, err := writeNew(fd, ".infraops-test", []byte("new bytes"), nil, ops)
	if staged != nil || !errors.Is(err, writeErr) || !errors.Is(err, unlinkErr) || ownedName == "" {
		t.Fatal(staged, err, ownedName)
	}
	// Physical cleanup cannot succeed when the filesystem refuses unlink. The
	// error must be visible, and no incomplete .bak can have been published.
	if err := unix.Unlinkat(fd, ownedName, 0); err != nil {
		t.Fatal(err)
	}
	assertNoOwnedTemps(t, dir)
}
