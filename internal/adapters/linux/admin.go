package linux

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
)

type User struct {
	Name string `json:"name"`
	UID  uint32 `json:"uid"`
	GID  uint32 `json:"gid"`
	Home string `json:"home"`
}

func ListUsers(path string) ([]User, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, fmt.Errorf("open passwd database: %w", e)
	}
	defer f.Close()
	var out []User
	s := bufio.NewScanner(f)
	for s.Scan() {
		p := strings.Split(s.Text(), ":")
		if len(p) != 7 || strings.HasPrefix(p[0], "#") {
			continue
		}
		uid, e1 := strconv.ParseUint(p[2], 10, 32)
		gid, e2 := strconv.ParseUint(p[3], 10, 32)
		if e1 != nil || e2 != nil {
			continue
		}
		out = append(out, User{Name: p[0], UID: uint32(uid), GID: uint32(gid), Home: p[5]})
	}
	return out, s.Err()
}
func UserInfo(name string) (User, error) {
	u, e := user.Lookup(name)
	if e != nil {
		return User{}, fmt.Errorf("lookup user %q: %w", name, e)
	}
	uid, _ := strconv.ParseUint(u.Uid, 10, 32)
	gid, _ := strconv.ParseUint(u.Gid, 10, 32)
	return User{Name: u.Username, UID: uint32(uid), GID: uint32(gid), Home: u.HomeDir}, nil
}
func ServiceStatus(ctx context.Context, service string) (bool, string, error) {
	if strings.TrimSpace(service) == "" {
		return false, "", fmt.Errorf("service is required")
	}
	out, e := exec.CommandContext(ctx, "systemctl", "is-active", service).Output()
	status := strings.TrimSpace(string(out))
	if e != nil && status == "" {
		status = "inactive"
	}
	return status == "active", status, nil
}
