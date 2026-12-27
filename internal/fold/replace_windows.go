//go:build windows

package fold

import "github.com/jstar0/codexfold/internal/replacefile"

func replaceFile(source string, target string) error { return replacefile.Replace(source, target) }
