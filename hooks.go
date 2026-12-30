package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"
)

// A failed hook may already have changed a file or reloaded a service.
// Reconcile even if the observed values revert to the last successful ones.
type delivery struct {
	state
	failed bool
}

func (r rule) environment(name string, old delivery, current state) []string {
	changed := old.failed || old.values == nil || old.index != current.index
	env := []string{"IFACE=" + name, fmt.Sprintf("IFINDEX=%d", current.index)}
	for _, key := range r.Properties {
		changed = changed || old.values[key] != current.values[key]
		env = append(env, key+"="+current.values[key])
		if old.values != nil {
			env = append(env, "OLD_"+key+"="+old.values[key])
		}
	}
	if !changed {
		return nil
	}
	return env
}

// A rule handles one interface at a time. Only acknowledge a change after
// success, so a failed command can retry with the correct OLD_* values.
func (r rule) apply(ctx context.Context, old map[string]delivery, current snapshot) bool {
	ok := true
	for _, name := range r.Interfaces {
		next := current[name]
		if next.values == nil {
			next.values = map[string]string{} // missing or removed link
		}
		prev := old[name]
		env := r.environment(name, prev, next)
		if env == nil {
			continue
		}
		log := slog.With("hook", r.path, "interface", name)
		log.Info("running hook")
		cmdCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		cmd := exec.CommandContext(cmdCtx, r.path)
		cmd.Env = append(env, "PATH="+os.Getenv("PATH"))
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		err := cmd.Run()
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			log.Error("hook failed", "error", err)
			prev.failed = true
			old[name] = prev
			ok = false
			continue
		}
		old[name] = delivery{state: next}
	}
	return ok
}

func (r rule) run(ctx context.Context, updates <-chan snapshot) {
	old := map[string]delivery{}
	var latest snapshot
	var retry <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case latest = <-updates:
			if retry != nil {
				continue // Keep the latest state without hammering a failing hook.
			}
		case <-retry:
		}
		retry = nil
		if !r.apply(ctx, old, latest) {
			retry = time.After(5 * time.Second)
		}
	}
}

// Each rule gets a mailbox with the most recent complete snapshot. A slow
// command cannot stall the event loop or accumulate stale invocations.
type hooks []chan snapshot

func startHooks(ctx context.Context, rules []rule) (hooks, func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	workers := make(hooks, len(rules))
	for i, r := range rules {
		workers[i] = make(chan snapshot, 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.run(ctx, workers[i])
		}()
	}
	return workers, func() {
		cancel()
		wg.Wait()
	}
}

func (h hooks) publish(s snapshot) {
	for _, ch := range h {
		select {
		case <-ch:
		default:
		}
		ch <- s
	}
}
