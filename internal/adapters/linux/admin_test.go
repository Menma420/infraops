package linux

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListUsers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "passwd")
	if e := os.WriteFile(p, []byte("root:x:0:0:root:/root:/bin/sh\napp:x:1000:1000:app:/home/app:/bin/bash\n"), 0600); e != nil {
		t.Fatal(e)
	}
	u, e := ListUsers(p)
	if e != nil || len(u) != 2 || u[1].Name != "app" {
		t.Fatalf("users=%#v err=%v", u, e)
	}
}
