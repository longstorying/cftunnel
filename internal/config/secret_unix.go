//go:build !windows

package config

import "os"

func ensureConfigDir(path string) error  { return os.MkdirAll(path, 0700) }
func VerifyPrivateACLPath(string) error  { return nil }
func protectConfigFile(*os.File) error   { return nil }
func verifySecretFileACL(*os.File) error { return nil }
