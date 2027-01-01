//go:build !windows && !darwin

package service

import "github.com/jstar0/codexfold/internal/mountid"

func readMountIdentity(mountPoint string) ([]byte, error) { return mountid.Read(mountPoint) }
