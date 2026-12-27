package admin_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iomgaa-ycz/godwit/internal/authapi"
	"github.com/iomgaa-ycz/godwit/internal/config"
	"github.com/iomgaa-ycz/godwit/internal/kernel/contract"
	"github.com/iomgaa-ycz/godwit/internal/kernel/engine"
)

const probeAuthID = "probe-auth"

var probeList struct {
	mu      sync.Mutex
	block   chan struct{}
	entered chan struct{}
}

func armProbeList() (release func(), entered <-chan struct{}) {
	probeList.mu.Lock()
	defer probeList.mu.Unlock()
	block, in := make(chan struct{}), make(chan struct{}, 8)
	probeList.block, probeList.entered = block, in
	var once sync.Once
	return func() { once.Do(func() { close(block) }) }, in
}

func disarmProbeList() {
	probeList.mu.Lock()
	defer probeList.mu.Unlock()
	probeList.block, probeList.entered = nil, nil
}

type probeAuth struct{}

func (probeAuth) Authenticate(context.Context, *contract.Envelope) (contract.AuthVerdict, error) {
	return contract.AuthVerdict{Reject: &contract.Reject{Status: http.StatusUnauthorized, Message: "probe"}}, nil
}

func (probeAuth) ListKeys(ctx context.Context) ([]authapi.KeyInfo, error) {
	probeList.mu.Lock()
	block, entered := probeList.block, probeList.entered
	probeList.mu.Unlock()
	if block != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-block:
		case <-ctx.Done():
			return nil, fmt.Errorf("probe list: %w", ctx.Err())
		}
	}
	return []authapi.KeyInfo{{ID: "probe-key", Projects: []string{"probe-project"}}}, nil
}

func init() {
	contract.Register(contract.Manifest{
		ID:       probeAuthID,
		Slots:    []string{"auth"},
		Provides: []string{authapi.ServiceName},
		Apply: func(ctx contract.Ctx) error {
			undo, err := ctx.Registry().Auth(ctx.ID(), probeAuth{})
			if err != nil {
				return fmt.Errorf("register probe auth: %w", err)
			}
			ctx.OnDispose(undo)
			if err := ctx.Provide(authapi.ServiceName, probeAuth{}); err != nil {
				return fmt.Errorf("provide probe keys: %w", err)
			}
			return nil
		},
	})
}

func (w *world) twoVersions(t *testing.T) (staticChange, probeChange engine.Change) {
	t.Helper()
	if !strings.Contains(w.source, "  - id: static-keys\n") {
		t.Fatal("the world source lost its static-keys entry")
	}
	probeSource := strings.Replace(w.source, "  - id: static-keys\n", "  - id: "+probeAuthID+"\n", 1)
	i := strings.Index(probeSource, "    config:\n")
	if i < 0 {
		t.Fatal("the world source lost its static-keys config block")
	}
	probeSource = probeSource[:i]
	load := func(name, source string) engine.Change {
		path := filepath.Join(t.TempDir(), name)
		put(t, path, source)
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return engine.ReplaceConfig(cfg.Plugins, cfg.Options)
	}
	return load("static.yaml", w.source), load("probe.yaml", probeSource)
}

type configKeysAnswer struct {
	Keys []struct {
		ID     string `json:"id"`
		Source string `json:"source"`
	} `json:"keys"`
	AuthPlugins []string `json:"auth_plugins"`
	KeysListed  bool     `json:"keys_listed"`
}

func (w *world) getConfigKeys(ctx context.Context) (configKeysAnswer, error) {
	var out configKeysAnswer
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.server.URL+"/admin/v1/config", nil)
	if err != nil {
		return out, fmt.Errorf("request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+w.adminKey)
	res, err := w.server.Client().Do(req)
	if err != nil {
		return out, fmt.Errorf("do: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return out, fmt.Errorf("read: %w", err)
	}
	if res.StatusCode != 200 {
		return out, fmt.Errorf("status %d", res.StatusCode)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("decode: %w", err)
	}
	return out, nil
}

func coherent(got configKeysAnswer) error {
	switch {
	case slices.Equal(got.AuthPlugins, []string{"static-keys"}):
		if len(got.Keys) != 1 || got.Keys[0].ID != "test" || got.Keys[0].Source != "static-keys" {
			return fmt.Errorf("static-keys plugin set with keys %+v", got.Keys)
		}
	case slices.Equal(got.AuthPlugins, []string{probeAuthID}):
		if len(got.Keys) != 1 || got.Keys[0].ID != "probe-key" || got.Keys[0].Source != probeAuthID {
			return fmt.Errorf("probe plugin set with keys %+v", got.Keys)
		}
	default:
		return fmt.Errorf("unexpected auth plugins %v", got.AuthPlugins)
	}
	if !got.KeysListed {
		return fmt.Errorf("keys not listed")
	}
	return nil
}

func TestConfigKeysAndAuthPluginsComeFromOnePluginSetUnderHotReload(t *testing.T) {
	w := newWorld(t)
	staticChange, probeChange := w.twoVersions(t)
	t.Cleanup(disarmProbeList)
	disarmProbeList()

	stop := make(chan struct{})
	var swaps atomic.Int32
	reloaded := make(chan error, 1)
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				reloaded <- nil
				return
			default:
			}
			change := probeChange
			if i%2 == 1 {
				change = staticChange
			}
			if err := w.eng.Reload(t.Context(), change); err != nil {
				reloaded <- err
				return
			}
			swaps.Add(1)
		}
	}()
	var static, probe, reads atomic.Int32
	deadline := time.Now().Add(30 * time.Second)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for static.Load() == 0 || probe.Load() == 0 || reads.Load() < 200 || swaps.Load() < 2 {
				if time.Now().After(deadline) {
					t.Errorf("the reads saw static %d probe %d after %d reads", static.Load(), probe.Load(), reads.Load())
					return
				}
				got, err := w.getConfigKeys(t.Context())
				if err != nil {
					t.Errorf("read: %v", err)
					return
				}
				if err := coherent(got); err != nil {
					t.Errorf("an answer mixed two plugin sets: %v", err)
					return
				}
				reads.Add(1)
				if got.AuthPlugins[0] == probeAuthID {
					probe.Add(1)
				} else {
					static.Add(1)
				}
			}
		})
	}
	wg.Wait()
	close(stop)
	select {
	case err := <-reloaded:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the reload loop did not stop")
	}
	if swaps.Load() < 2 {
		t.Fatalf("only %d hot reloads ran during the reads", swaps.Load())
	}
}

func TestBlockedKeyListDoesNotBlockAHotReload(t *testing.T) {
	w := newWorld(t)
	staticChange, probeChange := w.twoVersions(t)
	t.Cleanup(disarmProbeList)
	disarmProbeList()
	if err := w.eng.Reload(t.Context(), probeChange); err != nil {
		t.Fatal(err)
	}
	release, entered := armProbeList()
	t.Cleanup(release)

	type result struct {
		got configKeysAnswer
		err error
	}
	blocked := make(chan result, 1)
	go func() {
		got, err := w.getConfigKeys(t.Context())
		blocked <- result{got, err}
	}()
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		t.Fatal("the key list was never requested")
	}

	reloaded := make(chan error, 1)
	go func() { reloaded <- w.eng.Reload(context.Background(), staticChange) }()
	select {
	case err := <-reloaded:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("a hot reload waited for the blocked key list")
	}

	select {
	case <-blocked:
		t.Fatal("the read ended before its key list was released")
	default:
	}
	release()
	select {
	case r := <-blocked:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if err := coherent(r.got); err != nil || !slices.Equal(r.got.AuthPlugins, []string{probeAuthID}) {
			t.Fatalf("the blocked read mixed plugin sets or lost its own set: %+v %v", r.got, err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the read did not finish after the key list was released")
	}
	fresh, err := w.getConfigKeys(t.Context())
	if err != nil || !slices.Equal(fresh.AuthPlugins, []string{"static-keys"}) || coherent(fresh) != nil {
		t.Fatalf("a new read after the reload: %+v %v", fresh, err)
	}
}
