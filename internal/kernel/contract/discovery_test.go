package contract_test

import (
	"context"
	"testing"

	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
)

type listingContract struct{ contract.Upstream }

func (listingContract) ListModels(context.Context, contract.UpstreamAccount) ([]contract.ListedModel, error) {
	return []contract.ListedModel{{Name: "model"}}, nil
}

func TestDiscoveryContract(t *testing.T) {
	var lister contract.ModelLister = listingContract{}
	models, err := lister.ListModels(t.Context(), contract.UpstreamAccount{})
	if err != nil || len(models) != 1 || models[0].Name != "model" {
		t.Fatal(models, err)
	}
	if contract.CauseDiscovery != contract.ChangeCause("discovery") {
		t.Fatal(contract.CauseDiscovery)
	}
}
