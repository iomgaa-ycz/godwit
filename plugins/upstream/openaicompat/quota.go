package openaicompat

import (
	"context"
	"fmt"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/upstreamkit/glmcoding"
)

func (*adapter) QuotaInterval(acct contract.UpstreamAccount) time.Duration {
	s, ok := acct.Settings.(glmcoding.Settings)
	if !ok {
		return 0
	}
	return s.Plan.Interval()
}

func (a *adapter) QueryQuota(ctx context.Context, acct contract.UpstreamAccount) (contract.QuotaSignal, error) {
	s, ok := acct.Settings.(glmcoding.Settings)
	if !ok {
		return contract.QuotaSignal{}, fmt.Errorf("%s: invalid parsed quota settings", ID)
	}
	q, err := glmcoding.Query(ctx, a.client, s.Plan, s.BaseURL, acct)
	if err != nil {
		return q, fmt.Errorf("%s: %w", ID, err)
	}
	return q, nil
}
