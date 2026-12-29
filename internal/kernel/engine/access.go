package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
	"github.com/iomgaa-ycz/godwit/internal/modelkey"
)

type access struct {
	proj *projectRef

	accounts map[string]struct{}
	models   map[string]struct{}

	callerScoped bool
}

func newAccess(proj *projectRef, verdict hook.Verdict) access {
	a := access{proj: proj, callerScoped: verdict.AllowedAccounts != nil}
	if proj != nil {
		a.accounts = proj.allow
	}
	if verdict.AllowedAccounts != nil {
		listed := make(map[string]struct{}, len(verdict.AllowedAccounts))
		for _, id := range verdict.AllowedAccounts {
			if a.allowsAccount(id) {
				listed[id] = struct{}{}
			}
		}
		a.accounts = listed
	}
	if verdict.AllowedModels != nil {
		a.models = make(map[string]struct{}, len(verdict.AllowedModels))
		for _, model := range verdict.AllowedModels {
			a.models[modelkey.Key(model)] = struct{}{}
		}
	}
	return a
}

func (a access) allowsAccount(id string) bool {
	if a.accounts == nil {
		return true
	}
	_, ok := a.accounts[id]
	return ok
}

func (a access) allowsModel(model string) bool {
	if !a.proj.allows(model) {
		return false
	}
	if a.models == nil {
		return true
	}
	_, ok := a.models[modelkey.Key(model)]
	return ok
}

func (a access) poolSegment() string {
	if !a.callerScoped || len(a.accounts) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(slices.Sorted(maps.Keys(a.accounts)), "\x00")))
	return "scope/" + hex.EncodeToString(sum[:8])
}
