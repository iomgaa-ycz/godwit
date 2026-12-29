package authapi

import (
	"net/http"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func DeclaredProject(h http.Header) (string, *contract.Reject) {
	vs := h.Values(contract.HeaderProject)
	switch len(vs) {
	case 0:
		return "", nil
	case 1:
		if p := strings.TrimSpace(vs[0]); p != "" {
			return p, nil
		}
		return "", &contract.Reject{Status: http.StatusBadRequest, Message: contract.HeaderProject + " is empty"}
	}
	return "", &contract.Reject{Status: http.StatusBadRequest, Message: contract.HeaderProject + " is given more than once"}
}

func ProjectRequired() *contract.Reject {
	return &contract.Reject{Status: http.StatusBadRequest, Code: "project_required", Message: "this key must name a project in " + contract.HeaderProject}
}

func ProjectNotAllowed() *contract.Reject {
	return &contract.Reject{
		Status:  http.StatusForbidden,
		Message: "this key may not be used for the project named in " + contract.HeaderProject,
		Type:    "permission_error",
		Code:    "project_not_allowed",
	}
}
