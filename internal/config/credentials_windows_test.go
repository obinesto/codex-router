package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestCredentialFileAccess(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	path := CredentialPath()
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"synthetic-first-key", "synthetic-replacement-key"} {
		keys := Keys{Groq: key}
		if err := keys.Save(); err != nil {
			t.Fatal(err)
		}
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		control, _, err := sd.Control()
		if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
			t.Fatal("credential file inherits permissions")
		}
		acl, _, err := sd.DACL()
		if err != nil || acl == nil || acl.AceCount != 1 {
			t.Fatal("expected one access rule for the credential file")
		}
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, 0, &ace); err != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			!(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
			t.Fatal("credential file must grant access only to the current account")
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte(key)) {
			t.Fatal("expected encrypted credential data")
		}
		if got, err := ReadCredentials(path); err != nil || got != keys {
			t.Fatal("credential round trip failed")
		}
	}
}
