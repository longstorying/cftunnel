//go:build windows

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsPrivateCredentialDirectoryAndFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := ensureConfigDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPrivateACLPath(dir); err != nil {
		t.Fatal(err)
	}
	f, err := os.CreateTemp(dir, ".credential-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := protectConfigFile(f); err != nil {
		t.Fatal(err)
	}
	if err := VerifySecretFile(f); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsCredentialACLRejectsBroadGrant(t *testing.T) {
	u, err := runUserSID()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%sD:P(A;;FR;;;WD)", u.String()))
	if err != nil {
		t.Fatal(err)
	}
	if err := privateACL(sd); err == nil {
		t.Fatal("credential ACL unexpectedly accepted a grant to all users")
	}
}
