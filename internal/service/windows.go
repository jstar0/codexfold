package service

import (
	"encoding/json"
	"errors"
)

// On Windows the Task Scheduler starts codexfold-service.exe when the person
// logs on. That small program has no window. It runs what the definition says,
// starts it again after a crash, and ends it cleanly when asked to. None of it
// needs administrator rights.

// WindowsDefinition is the service file. codexfold-service.exe reads it.
type WindowsDefinition struct {
	Label     string   `json:"label"`
	Program   string   `json:"program"`
	Arguments []string `json:"arguments"`
	Stdout    string   `json:"stdout"`
	Stderr    string   `json:"stderr"`
}

type windowsFormat struct{}

func (windowsFormat) Render(options Options) ([]byte, error) {
	arguments, err := ServeArguments(options)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(WindowsDefinition{
		Label: options.Label, Program: options.BinaryPath, Arguments: arguments,
		Stdout: options.StdoutPath, Stderr: options.StderrPath,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (windowsFormat) Binary(data []byte) (string, error) {
	definition, err := parseWindowsDefinition(data)
	return definition.Program, err
}

func (windowsFormat) Label(_ string, data []byte) (string, error) {
	definition, err := parseWindowsDefinition(data)
	return definition.Label, err
}

func parseWindowsDefinition(data []byte) (WindowsDefinition, error) {
	var definition WindowsDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return WindowsDefinition{}, err
	}
	if definition.Program == "" || !safeLabel(definition.Label) {
		return WindowsDefinition{}, errors.New("the service definition has no program or no label")
	}
	return definition, nil
}

// argument returns the value after flag, or "" when it is not there.
func (d WindowsDefinition) argument(flag string) string {
	for index := 0; index+1 < len(d.Arguments); index++ {
		if d.Arguments[index] == flag {
			return d.Arguments[index+1]
		}
	}
	return ""
}
