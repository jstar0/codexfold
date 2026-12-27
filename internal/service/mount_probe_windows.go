package service

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
)

// defaultMountProbe tells a CodexFold mount that answers from an ordinary
// folder and from any other mount.
func defaultMountProbe(path string) error {
	present, err := MountPresent(path)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("path is not a mount root")
	}
	value, err := readMountIdentity(path)
	if err != nil {
		return err
	}
	return mountid.Validate(value)
}

// mountAnswerTimeout is how long a mount may take to say what it is. One whose
// service hangs never answers, and whoever asks for the status must not hang too.
const mountAnswerTimeout = 2 * time.Second

func readMountIdentity(path string) ([]byte, error) {
	// An ordinary folder needs no service to answer.
	if present, err := MountPresent(path); err != nil {
		return nil, err
	} else if present {
		if err := mountid.Answers(path, mountAnswerTimeout); err != nil {
			return nil, err
		}
	}
	type answer struct {
		value []byte
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		value, err := mountid.Read(path)
		answers <- answer{value, err}
	}()
	select {
	case answer := <-answers:
		return answer.value, answer.err
	case <-time.After(mountAnswerTimeout):
		return nil, fmt.Errorf("the mount did not answer within %s", mountAnswerTimeout)
	}
}

// MountPresent reports whether anything is mounted at path. A mounted folder
// leads to a volume; a junction, which looks alike, leads to another folder.
func MountPresent(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
		return false, nil
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false, err
	}
	target = strings.ToLower(target)
	return strings.HasPrefix(target, `\device\`) || strings.HasPrefix(target, `\??\volume{`) || strings.HasPrefix(target, `\\?\volume{`), nil
}
