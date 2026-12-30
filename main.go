// networkd-watcher runs local hooks when networkd's view of a link changes.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: networkd-watcher <rule-directory>")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := watch(ctx, os.Args[1]); err != nil && ctx.Err() == nil {
		slog.Error("watch failed", "error", err)
		os.Exit(1)
	}
}

const (
	networkd = "org.freedesktop.network1"
	manager  = "/org/freedesktop/network1"
)

func watch(ctx context.Context, dir string) error {
	rules, err := loadRules(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bus, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer bus.Close()

	// Subscribe before the first snapshot, including while networkd is starting.
	signals := make(chan *dbus.Signal, 32)
	bus.Signal(signals)
	defer bus.RemoveSignal(signals)
	if err := bus.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(networkd),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchPathNamespace(manager+"/link"),
	); err != nil {
		return err
	}
	if err := bus.AddMatchSignalContext(ctx,
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, networkd),
	); err != nil {
		return err
	}
	changes, err := watchLinks(ctx)
	if err != nil {
		return err
	}

	workers, stop := startHooks(ctx, rules)
	defer stop()
	obj := bus.Object(networkd, manager)
	refresh := func() error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var data string
		if err := obj.CallWithContext(ctx, networkd+".Manager.Describe", dbus.FlagNoAutoStart).Store(&data); err != nil {
			return err
		}
		links, err := parseLinks([]byte(data))
		if err != nil {
			return err
		}
		workers.publish(links)
		return nil
	}

	// A burst of netlink and D-Bus signals describes a single configuration
	// change. Bound the delay even if another interface is constantly busy.
	// Periodic reconciliation also covers lost events and a late networkd.
	reconcile := time.NewTicker(time.Minute)
	defer reconcile.Stop()
	pending := time.After(0)
	schedule := func() {
		if pending == nil {
			pending = time.After(100 * time.Millisecond)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case _, ok := <-signals:
			if !ok {
				return errors.New("system bus closed")
			}
			schedule()
		case err := <-changes:
			if err != nil {
				return err
			}
			schedule()
		case <-reconcile.C:
			schedule()
		case <-pending:
			pending = nil
			if err := refresh(); err != nil {
				// A failed read is not an empty network. Preserve live hooks.
				slog.Warn("reading networkd state", "error", err)
				pending = time.After(2 * time.Second)
			}
		}
	}
}
