package pricing

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

const storedVersion = 1

//go:embed catalog.json
var embeddedSnapshot []byte

var Builtin = sync.OnceValues(func() (Snapshot, error) { return ParseSnapshot(embeddedSnapshot) })

type Response struct {
	URL       string
	FetchedAt time.Time
	Body      []byte
}

type Origin struct {
	URL       string
	FetchedAt time.Time
	SHA256    string
}

type Snapshot struct {
	Catalog       Catalog
	CatalogOrigin Origin
	Rates         ExchangeRates
	RatesOrigin   Origin
}

type storedData struct {
	URL       string          `json:"url"`
	FetchedAt time.Time       `json:"fetched_at"`
	SHA256    string          `json:"sha256,omitempty"`
	Data      json.RawMessage `json:"data"`
}

type storedSnapshot struct {
	Version int        `json:"version"`
	Catalog storedData `json:"catalog"`
	Rates   storedData `json:"fx"`
}

func BuildSnapshot(catalog, rates Response) ([]byte, error) {
	c, err := ParseCatalog(catalog.Body)
	if err != nil {
		return nil, err
	}
	r, err := ParseReferenceRates(rates.Body)
	if err != nil {
		return nil, err
	}
	out := storedSnapshot{Version: storedVersion}
	if out.Catalog, err = catalog.store(c); err != nil {
		return nil, err
	}
	if out.Rates, err = rates.store(r); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		return nil, fmt.Errorf("encode the snapshot: %w", err)
	}
	return append(data, '\n'), nil
}

func (r Response) store(parsed json.Marshaler) (storedData, error) {
	data, err := parsed.MarshalJSON()
	if err != nil {
		return storedData{}, fmt.Errorf("encode the data of the snapshot: %w", err)
	}
	sum := sha256.Sum256(r.Body)
	return storedData{URL: r.URL, FetchedAt: r.FetchedAt.UTC(), SHA256: hex.EncodeToString(sum[:]), Data: data}, nil
}

func ParseSnapshot(raw []byte) (Snapshot, error) {
	var in storedSnapshot
	if err := decodeStrict(raw, &in); err != nil {
		return Snapshot{}, fmt.Errorf("read the snapshot: %w", err)
	}
	if in.Version != storedVersion {
		return Snapshot{}, fmt.Errorf("the snapshot has format version %d, not %d", in.Version, storedVersion)
	}
	out := Snapshot{CatalogOrigin: in.Catalog.origin(), RatesOrigin: in.Rates.origin()}
	for _, o := range []Origin{out.CatalogOrigin, out.RatesOrigin} {
		if sum, err := hex.DecodeString(o.SHA256); err != nil || len(sum) != sha256.Size || o.URL == "" || o.FetchedAt.IsZero() {
			return Snapshot{}, errors.New("the snapshot does not name the address, the time and the SHA-256 of both responses")
		}
	}
	var err error
	if out.Catalog, err = ParseCatalog(in.Catalog.Data); err != nil {
		return Snapshot{}, err
	}
	if out.Rates, err = parseStoredRates(in.Rates.Data); err != nil {
		return Snapshot{}, err
	}
	return out, nil
}

func (d storedData) origin() Origin {
	return Origin{URL: d.URL, FetchedAt: d.FetchedAt, SHA256: d.SHA256}
}

func decodeStrict(raw []byte, to any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(to); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("data after the end")
	}
	return nil
}
