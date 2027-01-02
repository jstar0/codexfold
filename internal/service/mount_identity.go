//go:build !windows

package service

import (
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
)

// mountAnswerTimeout is for a computer that is very busy. A mount that works
// answers within milliseconds.
const mountAnswerTimeout = 10 * time.Second

func readMountIdentity(path string) ([]byte, error) {
	// An ordinary folder needs no service to answer.
	if present, err := MountPresent(path); err != nil {
		return nil, err
	} else if present {
		if err := mountid.Answers(path, mountAnswerTimeout); err != nil {
			return nil, err
		}
	}
	return mountid.Read(path)
}
