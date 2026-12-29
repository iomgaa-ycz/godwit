package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

func main() {
	directory := flag.String("scenarios", "api/sdk/scenarios", "directory of the scenario files")
	flag.Parse()
	if err := serve(context.Background(), *directory, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sdkstub:", err)
		os.Exit(1)
	}
}

func serve(ctx context.Context, directory string, in io.Reader, out io.Writer) error {
	loaded, err := loadScenarios(os.DirFS(directory))
	if err != nil {
		return err
	}
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen for control requests: %w", err)
	}
	control := &control{scenarios: loaded, runs: map[string]*run{}}
	defer control.stop()
	server := &http.Server{Handler: control.handler(), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	if err := json.NewEncoder(out).Encode(map[string]string{"control_url": "http://" + listener.Addr().String()}); err != nil {
		return errors.Join(fmt.Errorf("announce the control address: %w", err), server.Close())
	}
	if _, err := io.Copy(io.Discard, in); err != nil {
		return errors.Join(fmt.Errorf("wait for the end of input: %w", err), server.Close())
	}
	if err := server.Close(); err != nil {
		return fmt.Errorf("stop the control server: %w", err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve control requests: %w", err)
	}
	return nil
}

type control struct {
	scenarios map[string]scenario

	mu   sync.Mutex
	next int
	runs map[string]*run
}

func (c *control) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /scenarios/{id}/runs", c.start)
	mux.HandleFunc("POST /runs/{run}/verify", c.verify)
	return mux
}

func (c *control) start(w http.ResponseWriter, r *http.Request) {
	item, ok := c.scenarios[r.PathValue("id")]
	if !ok {
		http.Error(w, "unknown scenario", http.StatusNotFound)
		return
	}
	started, err := startRun(r.Context(), item)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	c.mu.Lock()
	c.next++
	id := strconv.Itoa(c.next)
	c.runs[id] = started
	c.mu.Unlock()
	reply(w, map[string]string{"run": id, "base_url": started.baseURL})
}

func (c *control) verify(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("run")
	c.mu.Lock()
	finished, ok := c.runs[id]
	delete(c.runs, id)
	c.mu.Unlock()
	if !ok {
		http.Error(w, "unknown run", http.StatusNotFound)
		return
	}
	finished.stop()
	var seen observation
	if err := decodeStrict(r.Body, &seen); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	failures := finished.verify(seen)
	if failures == nil {
		failures = []string{}
	}
	reply(w, map[string]any{"ok": len(failures) == 0, "failures": failures})
}

func (c *control) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, started := range c.runs {
		started.stop()
	}
}

func reply(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
