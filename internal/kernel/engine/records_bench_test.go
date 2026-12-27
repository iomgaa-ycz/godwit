package engine

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/account"
	"github.com/iomgaa-ycz/godwit/internal/kernel/admission"
	"github.com/iomgaa-ycz/godwit/internal/kernel/breaker"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/hook"
)

func candidateViewBenchmark(b *testing.B) (*run, time.Time) {
	b.Helper()
	var accounts []account.Account
	for i := range 16 {
		accounts = append(accounts, account.Account{ID: fmt.Sprint(i), Adapter: "adapter", Models: []string{"m"}})
	}
	table, err := account.New(accounts)
	if err != nil {
		b.Fatal(err)
	}
	gates, err := breaker.New(slog.New(slog.DiscardHandler), func(string) {})
	if err != nil {
		b.Fatal(err)
	}
	now := time.Now()
	for i := range 8 {
		if err := table.Fail(fmt.Sprint(i), 1, "m", &contract.Failure{Category: contract.SourceDead}, false, now); err != nil {
			b.Fatal(err)
		}
	}
	return &run{e: &Engine{accounts: table, breakers: gates}, model: "m"}, now
}

func BenchmarkCandidateViewWithoutObserver(b *testing.B) {
	c, now := candidateViewBenchmark(b)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if len(c.view(now).cands) != 8 {
			b.Fatal("candidate count")
		}
	}
}

func BenchmarkCandidateViewWithObserver(b *testing.B) {
	c, now := candidateViewBenchmark(b)
	c.trace = &callTrace{}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if len(c.view(now).cands) != 8 {
			b.Fatal("candidate count")
		}
	}
}

type recordBenchmarkKind struct{ contract.Kind }

func (recordBenchmarkKind) Complete(_ context.Context, _ *contract.Call, answer contract.Answer, _ contract.SubAttempter) (contract.Answer, error) {
	return answer, nil
}

func BenchmarkCompleteWithoutObserver(b *testing.B) {
	logger := slog.New(slog.DiscardHandler)
	scope := hook.NewCallScope(context.Background(), time.Time{})
	defer scope.End()
	c := &run{g: hook.NewGuard(logger), scope: scope, kind: hook.Part[contract.Kind]{PluginID: "kind", Impl: recordBenchmarkKind{}}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, verdict := c.complete(contract.Answer{}, nil); verdict.Kind != hook.VerdictOK {
			b.Fatal("completion")
		}
	}
}

func BenchmarkAdmissionWithoutObserver(b *testing.B) {
	logger := slog.New(slog.DiscardHandler)
	table, err := account.New([]account.Account{{ID: "a", Adapter: "adapter", Models: []string{"m"}}})
	if err != nil {
		b.Fatal(err)
	}
	scope := hook.NewCallScope(context.Background(), time.Time{})
	defer scope.End()
	c := &run{e: &Engine{accounts: table, admit: admission.New(), log: logger}, scope: scope}
	c.own.policy.StallWindow = time.Minute
	c.led.start = time.Now()
	attempt := &attempt{c: c, acct: contract.UpstreamAccount{ID: "a"}, gen: 1, candidateModel: "m"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, result, _ := c.admitAttempt(attempt, []account.Candidate{{Account: attempt.acct, Model: "m", Generation: 1}}, 0, nil, map[string]struct{}{}, false); result != admitSend {
			b.Fatal("admission")
		}
		attempt.permit.Release()
	}
}
