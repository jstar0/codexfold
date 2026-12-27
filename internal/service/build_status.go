package service

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/mountid"
)

type BuildStatus struct {
	Healthy               bool   `json:"healthy"`
	RunningBuildSHA256    string `json:"running_build_sha256,omitempty"`
	ConfiguredBinaryPath  string `json:"configured_binary_path,omitempty"`
	ConfiguredBuildSHA256 string `json:"configured_build_sha256,omitempty"`
	Error                 string `json:"error,omitempty"`
}

func InspectBuild(platform Platform, definitionPath string, mountPoint string) BuildStatus {
	status := BuildStatus{}
	binaryPath, err := DefinitionBinary(platform, definitionPath)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.ConfiguredBinaryPath = binaryPath
	status.ConfiguredBuildSHA256, err = buildid.FileSHA256(binaryPath)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	identityBytes, err := readMountIdentity(mountPoint)
	if err != nil {
		status.Error = fmt.Sprintf("read running mount build identity: %v", err)
		return status
	}
	identity, err := mountid.Parse(identityBytes)
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.RunningBuildSHA256 = identity.BuildSHA256
	if status.RunningBuildSHA256 == "" {
		status.Error = "running mount identity does not include a build SHA-256"
		return status
	}
	if status.RunningBuildSHA256 != status.ConfiguredBuildSHA256 {
		status.Error = "running daemon build does not match the configured binary on disk"
		return status
	}
	status.Healthy = true
	return status
}

// VerifyBuild fails unless the mount is served by the installed program.
func VerifyBuild(platform Platform, definitionPath string, mountPoint string) error {
	status := InspectBuild(platform, definitionPath, mountPoint)
	if !status.Healthy {
		return fmt.Errorf("filesystem service build verification failed: %s", status.Error)
	}
	return nil
}

func DefinitionBinary(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	format, err := formatOf(platform)
	if err != nil {
		return "", err
	}
	binary, err := format.Binary(definition)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(binary) {
		return "", errors.New("configured service binary path is not absolute")
	}
	return filepath.Clean(binary), nil
}

func DefinitionLauncher(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	if platform != PlatformLaunchd {
		return "", nil
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	if len(arguments) < 3 || arguments[1] != "--run-helper" {
		return "", nil
	}
	if !filepath.IsAbs(arguments[0]) {
		return "", errors.New("configured service launcher path is not absolute")
	}
	return filepath.Clean(arguments[0]), nil
}

func DefinitionFrontend(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	if platform != PlatformLaunchd {
		return "fuse", nil
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	for index := 0; index < len(arguments); index++ {
		if arguments[index] != "--frontend" {
			continue
		}
		if index+1 >= len(arguments) {
			return "", errors.New("launchd definition has an incomplete --frontend argument")
		}
		if arguments[index+1] != "fuse" && arguments[index+1] != "native-fskit" {
			return "", fmt.Errorf("launchd definition has unsupported frontend %q", arguments[index+1])
		}
		return arguments[index+1], nil
	}
	return "fuse", nil
}

func DefinitionFSKitResource(platform Platform, definitionPath string) (string, error) {
	frontend, err := DefinitionFrontend(platform, definitionPath)
	if err != nil {
		return "", err
	}
	if frontend != "native-fskit" {
		return "", nil
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	for index := 0; index < len(arguments); index++ {
		if arguments[index] != "--fskit-resource" {
			continue
		}
		if index+1 >= len(arguments) || !filepath.IsAbs(arguments[index+1]) {
			return "", errors.New("launchd definition has an invalid --fskit-resource argument")
		}
		return filepath.Clean(arguments[index+1]), nil
	}
	return "", errors.New("native-fskit launchd definition has no --fskit-resource argument")
}

// DefinitionMountPoint reports the --mount argument of a native-fskit launchd
// definition. It returns an empty string for non-native-fskit definitions.
func DefinitionMountPoint(platform Platform, definitionPath string) (string, error) {
	frontend, err := DefinitionFrontend(platform, definitionPath)
	if err != nil {
		return "", err
	}
	if frontend != "native-fskit" {
		return "", nil
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	for index := 0; index < len(arguments); index++ {
		if arguments[index] != "--mount" {
			continue
		}
		if index+1 >= len(arguments) || !filepath.IsAbs(arguments[index+1]) {
			return "", errors.New("launchd definition has an invalid --mount argument")
		}
		return filepath.Clean(arguments[index+1]), nil
	}
	return "", errors.New("native-fskit launchd definition has no --mount argument")
}

func DefinitionStore(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	if platform != PlatformLaunchd {
		return "", errors.New("service store inspection is currently available only for launchd definitions")
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	for index := 0; index < len(arguments); index++ {
		if arguments[index] != "--store" {
			continue
		}
		if index+1 >= len(arguments) || !filepath.IsAbs(arguments[index+1]) {
			return "", errors.New("launchd definition has an invalid --store argument")
		}
		return filepath.Clean(arguments[index+1]), nil
	}
	return "", errors.New("launchd definition has no --store argument")
}

// DefinitionNativeRoot returns the retained native tree configured for a
// canonical native-FSKit service. This is intentionally limited to launchd:
// native FSKit is the macOS frontend and other service definitions do not yet
// expose an equivalent introspection contract.
func DefinitionNativeRoot(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	if platform != PlatformLaunchd {
		return "", errors.New("native root inspection is currently available only for launchd definitions")
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	for index := 0; index < len(arguments); index++ {
		if arguments[index] != "--native-root" {
			continue
		}
		if index+1 >= len(arguments) || !filepath.IsAbs(arguments[index+1]) {
			return "", errors.New("launchd definition has an invalid --native-root argument")
		}
		return filepath.Clean(arguments[index+1]), nil
	}
	return "", errors.New("launchd definition has no --native-root argument")
}

func DefinitionLabel(platform Platform, definitionPath string) (string, error) {
	if !filepath.IsAbs(definitionPath) {
		return "", errors.New("absolute service definition path is required")
	}
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return "", err
	}
	format, err := formatOf(platform)
	if err != nil {
		return "", err
	}
	label, err := format.Label(definitionPath, definition)
	if err != nil {
		return "", err
	}
	if !safeLabel(label) {
		return "", errors.New("configured service label is invalid")
	}
	return label, nil
}

func launchdDefinitionBinary(definition []byte) (string, error) {
	arguments, err := launchdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	if len(arguments) == 0 {
		return "", errors.New("launchd definition has no ProgramArguments binary")
	}
	if len(arguments) >= 3 && arguments[1] == "--run-helper" {
		return arguments[2], nil
	}
	return arguments[0], nil
}

func launchdDefinitionArguments(definition []byte) ([]string, error) {
	decoder := xml.NewDecoder(strings.NewReader(string(definition)))
	wantArguments := false
	inArguments := false
	arguments := make([]string, 0, 16)
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch element := token.(type) {
		case xml.StartElement:
			switch element.Name.Local {
			case "key":
				var key string
				if err := decoder.DecodeElement(&key, &element); err != nil {
					return nil, err
				}
				wantArguments = key == "ProgramArguments"
			case "array":
				if wantArguments {
					inArguments = true
					wantArguments = false
				}
			case "string":
				if inArguments {
					var argument string
					if err := decoder.DecodeElement(&argument, &element); err != nil {
						return nil, err
					}
					arguments = append(arguments, argument)
				}
			}
		case xml.EndElement:
			if element.Name.Local == "array" && inArguments {
				return arguments, nil
			}
		}
	}
	return nil, errors.New("launchd definition has no ProgramArguments array")
}

func launchdDefinitionLabel(definition []byte) (string, error) {
	decoder := xml.NewDecoder(strings.NewReader(string(definition)))
	wantLabel := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key":
			var key string
			if err := decoder.DecodeElement(&key, &start); err != nil {
				return "", err
			}
			wantLabel = key == "Label"
		case "string":
			if wantLabel {
				var label string
				if err := decoder.DecodeElement(&label, &start); err != nil {
					return "", err
				}
				return label, nil
			}
		}
	}
	return "", errors.New("launchd definition has no Label")
}

func systemdDefinitionBinary(definition []byte) (string, error) {
	arguments, err := systemdDefinitionArguments(definition)
	if err != nil {
		return "", err
	}
	return arguments[0], nil
}

// systemdDefinitionArguments undoes quoteSystemdArgument.
func systemdDefinitionArguments(definition []byte) ([]string, error) {
	for _, line := range strings.Split(string(definition), "\n") {
		value, found := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=:")
		if !found {
			continue
		}
		var arguments []string
		for value = strings.TrimSpace(value); value != ""; value = strings.TrimSpace(value) {
			if value[0] != '"' {
				return nil, errors.New("systemd ExecStart argument is not quoted")
			}
			var argument strings.Builder
			index := 1
			for ; index < len(value) && value[index] != '"'; index++ {
				if value[index] == '\\' {
					index++
					if index == len(value) {
						break
					}
				}
				argument.WriteByte(value[index])
			}
			if index >= len(value) {
				return nil, errors.New("systemd ExecStart argument is missing its closing quote")
			}
			arguments = append(arguments, strings.ReplaceAll(argument.String(), "%%", "%"))
			value = value[index+1:]
		}
		if len(arguments) == 0 {
			break
		}
		return arguments, nil
	}
	return nil, errors.New("systemd definition has no ExecStart binary")
}

// DefinitionArguments is the command line an installed service runs, the
// program first.
func DefinitionArguments(platform Platform, definitionPath string) ([]string, error) {
	definition, err := os.ReadFile(filepath.Clean(definitionPath))
	if err != nil {
		return nil, err
	}
	switch platform {
	case PlatformLaunchd:
		return launchdDefinitionArguments(definition)
	case PlatformSystemd:
		return systemdDefinitionArguments(definition)
	case PlatformWindows:
		parsed, err := parseWindowsDefinition(definition)
		return append([]string{parsed.Program}, parsed.Arguments...), err
	default:
		return nil, ErrNotBuilt
	}
}
