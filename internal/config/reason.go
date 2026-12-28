package config

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	ReasonFallback    = "configuration file is invalid"
	ReasonAccountFile = "account file is invalid"

	reasonNoDocument          = "no YAML document"
	reasonManyDocuments       = "more than one YAML document"
	reasonSyntax              = "YAML syntax error"
	reasonUnknownField        = "unknown field"
	reasonWrongType           = "wrong value type"
	reasonDuplicateKey        = "duplicate key"
	reasonPluginEntry         = "plugin entry is empty"
	reasonPluginConfig        = "plugin config is invalid"
	reasonModelEntry          = "model list entry is empty"
	reasonModelTable          = "model table is invalid"
	reasonPolicyTable         = "policy table is invalid"
	reasonRecords             = "records is invalid"
	reasonEvents              = "events is invalid"
	reasonProjects            = "projects is invalid"
	reasonTrustedProxy        = "admin.trusted_proxies is invalid"
	reasonSecretEnvRemoved    = "admin.secret_env has been removed"
	reasonAdminStateDirNeeded = "admin.state_dir is required"
	reasonAdminStateDir       = "admin.state_dir is invalid"
	reasonProxy               = "proxy is invalid"
	reasonListen              = "listen is invalid"
	reasonDataDirNeeded       = "data_dir is required"
	reasonDataDir             = "data_dir is invalid"
	reasonShutdownWait        = "shutdown_wait is invalid"
)

type invalidError struct {
	phrase string
	line   int
	err    error
}

func (e *invalidError) Error() string { return e.err.Error() }

func (e *invalidError) Unwrap() error { return e.err }

func invalid(phrase string, line int, err error) error {
	return &invalidError{phrase: phrase, line: line, err: err}
}

func invalidf(phrase string, line int, format string, args ...any) error {
	return invalid(phrase, line, fmt.Errorf(format, args...))
}

func decodeFailure(what string, err error) error {
	err = fmt.Errorf("%s: %w", what, err)
	if typeErr := (*yaml.TypeError)(nil); errors.As(err, &typeErr) {
		return err
	}
	return invalid(reasonSyntax, 0, err)
}

func Reason(err error) string {
	if inv := (*invalidError)(nil); errors.As(err, &inv) {
		return withLine(inv.phrase, inv.line)
	}
	if typeErr := (*yaml.TypeError)(nil); errors.As(err, &typeErr) {
		return typeErrorReason(typeErr)
	}
	return ReasonFallback
}

func IsReadFailure(err error) bool {
	if inv := (*invalidError)(nil); errors.As(err, &inv) {
		return false
	}
	pathErr := (*fs.PathError)(nil)
	return errors.As(err, &pathErr)
}

var yamlLine = regexp.MustCompile(`^line ([1-9][0-9]{0,8}): `)

func typeErrorReason(err *yaml.TypeError) string {
	if len(err.Errors) == 0 {
		return ReasonFallback
	}
	m := yamlLine.FindStringSubmatch(err.Errors[0])
	if m == nil {
		return ReasonFallback
	}
	line, convErr := strconv.Atoi(m[1])
	if convErr != nil {
		return ReasonFallback
	}
	switch rest := err.Errors[0][len(m[0]):]; {
	case strings.HasPrefix(rest, "field ") && strings.Contains(rest, " not found in type "):
		return withLine(reasonUnknownField, line)
	case strings.HasPrefix(rest, "cannot unmarshal "):
		return withLine(reasonWrongType, line)
	case strings.HasPrefix(rest, "mapping key ") && strings.Contains(rest, " already defined at line "):
		return withLine(reasonDuplicateKey, line)
	}
	return ReasonFallback
}

func withLine(phrase string, line int) string {
	if line <= 0 {
		return phrase
	}
	return phrase + " (line " + strconv.Itoa(line) + ")"
}

type InvalidAccountFileError struct {
	Path string
	err  error
}

func (e *InvalidAccountFileError) Error() string { return e.err.Error() }

func (e *InvalidAccountFileError) Unwrap() error { return e.err }

func markAccountFile(path string, err error) error {
	pathErr := (*fs.PathError)(nil)
	if err == nil || errors.Is(err, ErrEmptyAccountFile) || errors.As(err, &pathErr) {
		return err
	}
	return &InvalidAccountFileError{Path: path, err: err}
}
