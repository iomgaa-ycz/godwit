package hook

import (
	"maps"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

func AddUsage(a, b contract.Usage) contract.Usage {
	out := make(contract.Usage, len(a)+len(b))
	maps.Copy(out, a)
	for name, q := range b {
		if previous, ok := out[name]; ok {
			q.Value += previous.Value
			switch {
			case previous.Source == contract.SourceEstimated || q.Source == contract.SourceEstimated:
				q.Source = contract.SourceEstimated
			case previous.Source == contract.SourceMeasured || q.Source == contract.SourceMeasured:
				q.Source = contract.SourceMeasured
			default:
				q.Source = contract.SourceUnavailable
			}
		}
		out[name] = q
	}
	return out
}

type Tally struct {
	g        *Guard
	adapter  string
	measures []contract.Measure
	base     contract.Usage
	u        contract.Usage
}

func (g *Guard) NewTally(adapter string, measures []contract.Measure) *Tally {
	return &Tally{g: g, adapter: adapter, measures: measures}
}

func (t *Tally) Event(ev contract.Event) Verdict {
	if ev.Class != contract.EventMetadata && ev.Class != contract.EventUsage {
		return Verdict{Kind: VerdictOK}
	}
	return t.add(StreamNext, ev.Usage)
}

func (t *Tally) Reported(v Verdict) Verdict {
	return t.add(UpstreamSend, v.Usage)
}

func (t *Tally) Result(res *contract.Result) Verdict {
	if res == nil {
		return Verdict{Kind: VerdictOK}
	}
	return t.add(UpstreamSend, res.Usage)
}

func (t *Tally) NextSend() {
	if t.u != nil {
		t.base = AddUsage(t.base, t.u)
		t.u = nil
	}
}

func (t *Tally) Usage() contract.Usage {
	if t.base == nil {
		return t.u
	}
	return AddUsage(t.base, t.u)
}

func (t *Tally) add(from Method, u contract.Usage) Verdict {
	if u == nil {
		return Verdict{Kind: VerdictOK}
	}
	if err := contract.ValidateUsage(t.measures, u); err != nil {
		return t.g.internal(Site{Method: from, PluginID: t.adapter}, "invalid usage, not merged",
			&contract.InternalError{Message: "upstream adapter gave invalid usage", Err: err})
	}
	t.u = contract.MergeUsage(t.u, u)
	return Verdict{Kind: VerdictOK}
}
