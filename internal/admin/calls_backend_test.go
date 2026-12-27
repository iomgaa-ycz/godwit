package admin

import (
	"context"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/ledgerapi"
)

func (*backend) AdminCallDetails(context.Context, time.Time) ([]ledgerapi.AdminCallDetail, error) {
	return []ledgerapi.AdminCallDetail{}, nil
}

func (*backend) AdminMeasures() []ledgerapi.AdminCallKindMeasures { return nil }

func (*backend) ProcessStart() time.Time { return time.Time{} }
