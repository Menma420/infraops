package configuration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testID = "0123456789abcdef0123456789abcdef"

func fileResource(text string) Resource {
	return Resource{Kind: "file", Name: FileRoot + "/example.conf", Content: &text, Desired: State{Present: Bool(true), Checksum: Digest(text)}}
}
func TestSafeFilesBackupVerifyAndCollision(t *testing.T) {
	dir := t.TempDir()
	f := SafeFiles{root: dir}
	path := filepath.Join(dir, "example.conf")
	if err := os.WriteFile(path, []byte("old"), 0640); err != nil {
		t.Fatal(err)
	}
	before, err := f.Inspect(context.Background(), FileRoot+"/example.conf")
	if err != nil {
		t.Fatal(err)
	}
	effect, err := f.Apply(context.Background(), fileResource("new"), before, testID)
	if err != nil || effect.BackupPath == "" {
		t.Fatal(effect, err)
	}
	data, err := os.ReadFile(effect.BackupPath)
	if err != nil || string(data) != "old" {
		t.Fatal(string(data), err)
	}
	info, _ := os.Stat(effect.BackupPath)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	info, _ = os.Stat(path)
	if info.Mode().Perm() != 0640 {
		t.Fatal("mode changed", info.Mode())
	}
	current, err := f.Inspect(context.Background(), FileRoot+"/example.conf")
	if err != nil || current.Checksum != Digest("new") {
		t.Fatal(current, err)
	}
	if _, err = f.Apply(context.Background(), fileResource("third"), current, testID); err == nil {
		t.Fatal("backup collision overwritten")
	}
	data, _ = os.ReadFile(path)
	if string(data) != "new" {
		t.Fatal("collision changed target")
	}
	data, _ = os.ReadFile(effect.BackupPath)
	if string(data) != "old" {
		t.Fatal("collision changed backup")
	}
	if _, err = f.Apply(context.Background(), fileResource("fourth"), before, strings.Repeat("1", 32)); err == nil {
		t.Fatal("changed file accepted")
	}
}
func TestSafeFilesRollbackExistingAndNew(t *testing.T) {
	for _, existing := range []bool{true, false} {
		t.Run(map[bool]string{true: "existing", false: "new"}[existing], func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "example.conf")
			if existing {
				if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f := SafeFiles{root: dir, verify: func(context.Context, string) (State, error) {
				return State{}, errors.New("controlled verification error")
			}}
			before, err := f.Inspect(context.Background(), FileRoot+"/example.conf")
			if err != nil {
				t.Fatal(err)
			}
			effect, err := f.Apply(context.Background(), fileResource("changed"), before, testID)
			if err == nil || effect.Rollback != "restored_previous_state" {
				t.Fatal(effect, err)
			}
			data, err := os.ReadFile(path)
			if existing && (err != nil || string(data) != "original") {
				t.Fatal(string(data), err)
			}
			if !existing && !os.IsNotExist(err) {
				t.Fatal("new file not removed", err)
			}
		})
	}
}
func TestSafeFilesRejectSymlinksHardlinksSpecialAndCancellation(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "directory", "backup-symlink", "root-symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			outside := filepath.Join(t.TempDir(), "outside")
			if err := os.WriteFile(outside, []byte("sensitive"), 0600); err != nil {
				t.Fatal(err)
			}
			f := SafeFiles{root: dir}
			path := filepath.Join(dir, "example.conf")
			var err error
			switch kind {
			case "symlink":
				err = os.Symlink(outside, path)
			case "hardlink":
				err = os.Link(outside, path)
			case "directory":
				err = os.Mkdir(path, 0700)
			case "backup-symlink":
				err = os.WriteFile(path, []byte("old"), 0600)
				if err == nil {
					err = os.Symlink(filepath.Dir(outside), filepath.Join(dir, ".infraops-backups"))
				}
			case "root-symlink":
				link := filepath.Join(t.TempDir(), "link")
				err = os.Symlink(dir, link)
				f.root = link
			}
			if err != nil {
				t.Fatal(err)
			}
			state, readErr := f.Inspect(context.Background(), FileRoot+"/example.conf")
			if kind == "backup-symlink" {
				if readErr != nil {
					t.Fatal(readErr)
				}
				_, err = f.Apply(context.Background(), fileResource("new"), state, testID)
			} else {
				err = readErr
			}
			if err == nil {
				t.Fatal("unsafe path accepted")
			}
			data, _ := os.ReadFile(outside)
			if string(data) != "sensitive" {
				t.Fatal("outside modified")
			}
		})
	}
	f := SafeFiles{root: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.Inspect(ctx, FileRoot+"/example.conf"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := f.Apply(ctx, fileResource("new"), State{}, testID); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := f.Inspect(context.Background(), "/etc/shadow"); err == nil {
		t.Fatal("sensitive path accepted")
	}
}
