package codex

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPrivateSocketDirectories(t *testing.T) {
	for i := 0; i < 2; i++ {
		dir, err := createSocketDirectory(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		// Inspect both the directory and the socket so a missing inherited
		// restriction on either object fails the test.
		socket := filepath.Join(dir, "s")
		listener, err := listenRemoteSocket(socket)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []struct{ kind, path string }{
			{"directory", dir},
			{"socket", socket},
		} {
			sd, err := windows.GetNamedSecurityInfo(endpoint.path, windows.SE_FILE_OBJECT,
				windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
			if err != nil {
				t.Fatalf("read %s security descriptor: %v", endpoint.kind, err)
			}
			owner, _, err := sd.Owner()
			if err != nil {
				t.Fatalf("read %s owner: %v", endpoint.kind, err)
			}
			if !owner.Equals(user.User.Sid) {
				t.Fatalf("unexpected %s owner: got %s, want %s", endpoint.kind, owner, user.User.Sid)
			}
			acl, _, err := sd.DACL()
			if err != nil {
				t.Fatalf("read %s DACL: %v", endpoint.kind, err)
			}
			if acl == nil || acl.AceCount != 1 {
				t.Fatalf("expected exactly one access rule for %s", endpoint.kind)
			}
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, 0, &ace); err != nil {
				t.Fatalf("read %s access rule: %v", endpoint.kind, err)
			}
			if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
				!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
				t.Fatalf("expected a user-only allow rule for %s", endpoint.kind)
			}
		}
	}
}

func TestJobEndsOwnedProcess(t *testing.T) {
	job, err := newProcessJob()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		_ = windows.CloseHandle(job)
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestJobChild$")
	cmd.Env = append(os.Environ(), "CODEX_ROUTER_JOB_CHILD=1")
	if err := startInJob(cmd, job, windows.CREATE_NO_WINDOW); err != nil {
		_ = windows.CloseHandle(job)
		t.Fatal(err)
	}
	if err := windows.CloseHandle(job); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("closing the job did not stop the owned process")
	}
}

func TestJobChild(t *testing.T) {
	if os.Getenv("CODEX_ROUTER_JOB_CHILD") == "1" {
		time.Sleep(30 * time.Second)
	}
}
