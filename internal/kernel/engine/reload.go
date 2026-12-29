package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/persist"
	"github.com/iomgaa-ycz/godwit/internal/kernel/pluginrt"
)

const accountFileSuffix = ".json"

type Change struct {
	kind    changeKind
	entries []pluginrt.Entry
	opts    Options
	acct    account.Account
	id      string
}

type changeKind uint8

const (
	changeConfig changeKind = iota + 1
	changePut
	changeRemove
)

func ReplaceConfig(entries []pluginrt.Entry, opts Options) Change {
	return Change{kind: changeConfig, entries: entries, opts: opts}
}

func PutAccount(a account.Account) Change { return Change{kind: changePut, acct: a} }

func RemoveAccount(id string) Change { return Change{kind: changeRemove, id: id} }

func (c Change) String() string {
	switch c.kind {
	case changeConfig:
		return "configuration"
	case changePut:
		return "put account " + c.acct.ID
	case changeRemove:
		return "remove account " + c.id
	default:
		return "no change"
	}
}

type inForce struct {
	entries []pluginrt.Entry
	opts    Options
	accts   []account.Account
}

func (v inForce) with(c Change) (inForce, error) {
	switch c.kind {
	case changeConfig:
		opts, err := c.opts.WithStoredProjects(v.opts.storedProjects())
		if err != nil {
			return v, err
		}
		v.entries, v.opts = slices.Clone(c.entries), opts
	case changePut:
		if i := slices.IndexFunc(v.accts, func(a account.Account) bool { return a.ID == c.acct.ID }); i >= 0 {
			v.accts[i] = c.acct
		} else {
			v.accts = append(v.accts, c.acct)
		}
		slices.SortStableFunc(v.accts, func(a, b account.Account) int {
			return strings.Compare(a.ID+accountFileSuffix, b.ID+accountFileSuffix)
		})
	case changeRemove:
		i := slices.IndexFunc(v.accts, func(a account.Account) bool { return a.ID == c.id })
		if i < 0 {
			return v, fmt.Errorf("account %q is not in force", c.id)
		}
		v.accts = slices.Delete(v.accts, i, i+1)
	default:
		return v, errors.New("no change given")
	}
	return v, nil
}

func reloadFailed(step int, what string, err error) error {
	return fmt.Errorf("engine: reload step %d (%s): %w", step, what, err)
}

func (e *Engine) Reload(ctx context.Context, c Change) (err error) {
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()

	next, err := inForce{entries: e.entries, opts: *e.opts.Load(), accts: e.accounts.Accounts()}.with(c)
	if err != nil {
		return fmt.Errorf("engine: reload: %w", err)
	}

	pr, err := e.rt.Prepare(next.entries)
	if err != nil {
		return reloadFailed(1, "prepare the plugins", err)
	}
	ended := false
	defer func() {
		if !ended {
			if derr := pr.Discard(); derr != nil {
				err = errors.Join(err, derr)
			}
		}
	}()

	if err := pr.CheckActive(next.entries); err != nil {
		return reloadFailed(2, "check the plugins", err)
	}
	if e.pluginCheck != nil {
		if err := e.pluginCheck(pr.Set()); err != nil {
			return reloadFailed(2, "check the plugins against the stored state", err)
		}
	}
	choice, err := checkSet(pr.Set(), next.opts)
	if err != nil {
		return reloadFailed(2, "check the plugin set", err)
	}

	if next.opts.DetailLimit, err = normalizeDetailLimit(next.opts.DetailLimit); err != nil {
		return reloadFailed(2, "check the records detail limit", err)
	}

	next.opts, err = preparePolicies(pr.Set(), next.opts, e.g, e.log)
	if err != nil {
		return reloadFailed(2, "check the policies", err)
	}
	if err := prepareProjects(next.opts, e.log); err != nil {
		return reloadFailed(2, "check the projects", err)
	}

	plan, err := account.NewPlan(next.accts, parseAccount(pr.Set(), e.g), lister(pr.Set()))
	if err != nil {
		return reloadFailed(3, "check the accounts", err)
	}

	cur, release := e.rt.Acquire()
	swapsStore := !choice.MemoryOnly && !cur.SameStore(pr.Set())
	_, hadStore := cur.Store()
	release()
	if swapsStore {
		settled, err := e.saver.SaveTo(ctx, choice.Store)

		pr.CleanupAfter(settled)
		if err != nil {
			return reloadFailed(4, "save the state into the new store plugin", err)
		}
	}

	ended = true

	e.publishMu.Lock()
	if err := pr.Commit(); err != nil {
		e.publishMu.Unlock()
		return reloadFailed(5, "publish the plugin set", err)
	}
	e.accounts.Apply(plan)

	e.breakers.Retain(accountIDs(next.accts))

	e.admit.Retain(accountIDs(next.accts))
	e.gov.Configure(projectLimits(next.opts.Projects))
	e.setOptions(next.opts)
	e.publishMu.Unlock()
	e.entries = next.entries
	e.saver.SetChoice(choice)
	if swapsStore {
		e.saver.RequestSave()
	}
	if choice.MemoryOnly && hadStore {
		persist.WarnMemoryOnly(e.log)
	}
	warnUnservedModels(e.log, next.opts, e.accounts.ServedKeys(), e.count)
	warnUnknownAccounts(e.log, next.opts, accountIDs(e.accounts.Accounts()))
	e.log.Info("configuration reloaded", "change", c.String())
	return nil
}

func accountIDs(accts []account.Account) []string {
	ids := make([]string, len(accts))
	for i, a := range accts {
		ids[i] = a.ID
	}
	return ids
}
