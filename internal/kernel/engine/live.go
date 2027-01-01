package engine

import "github.com/iomgaa-ycz/godwit/internal/ledgerapi"

type LiveRoute struct {
	Project string
	KeyID   string
	Model   string
	Account string
}

type LiveCall struct {
	LiveRoute
	ID       string
	Phase    ledgerapi.Phase
	Released bool
	Failed   int
	Switches int
}

type LiveEnds struct {
	Ended        int
	Recovered    int
	NotRecovered int
}

type LiveSnapshot struct {
	Calls []LiveCall
	Ends  map[LiveRoute]LiveEnds
}

type LiveWatch interface {
	Snapshot() LiveSnapshot
	Close()
}

type idleWatch struct{}

func (idleWatch) Snapshot() LiveSnapshot { return LiveSnapshot{} }

func (idleWatch) Close() {}

func (e *Engine) WatchLive() LiveWatch { return idleWatch{} }
