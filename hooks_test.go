package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func writeFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRules(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadRules(dir); err == nil {
		t.Fatal("no rules")
	}
	path := filepath.Join(dir, "test")
	valid := `{"interfaces":["eth0","eth0"],"properties":["IPV6_ADDRS","PD_ADDRS","PD_ADDRS"]}`
	writeFile(t, path+".json", valid, 0644)
	if _, err := loadRules(dir); err == nil {
		t.Fatal("missing script")
	}
	writeFile(t, path, "", 0644)
	if _, err := loadRules(dir); err == nil {
		t.Fatal("non-executable script")
	}
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`{}`, valid + `{}`, valid + `oops`,
		`{"interfaces":["eth0"],"properties":["unknown"]}`,
		`{"interfaces":["eth0"],"properties":["PD_ADDRS"],"watch":["PD_ADDRS"]}`,
		`{"interfaces":["eth0"],"properties":["PD_ADDRS"],"typo":true}`,
		`{"interfaces":["../bad"],"properties":["PD_ADDRS"]}`,
		`{"interfaces":[],"properties":["PD_ADDRS"]}`,
		`{"interfaces":["eth0"],"properties":[]}`,
	} {
		writeFile(t, path+".json", s, 0644)
		if _, err := loadRules(dir); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	for _, s := range []string{valid, `{"interfaces":["eth0"],"watch":["PD_ADDRS","IPV6_ADDRS"]}`} {
		writeFile(t, path+".json", s, 0644)
		rules, err := loadRules(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(rules) != 1 || rules[0].path != path || !slices.Equal(rules[0].Properties, []string{"IPV6_ADDRS", "PD_ADDRS"}) || !slices.Equal(rules[0].Interfaces, []string{"eth0"}) {
			t.Errorf("bad rule: %+v", rules)
		}
	}
}

func TestHookDelivery(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "hook")
	writeFile(t, path, "#!"+sh+"\n"+`set -eu
test -z "${UNWATCHED+x}"
printf '%s %s <%s> <%s> <%s>\n' "$IFACE" "$IFINDEX" "${OLD_IPV6_ADDRS-initial}" "$IPV6_ADDRS" "$OPERATIONAL_STATE" >> "$0.out"
test "$IPV6_ADDRS" != fail
`, 0755)
	r := rule{path: path, Interfaces: []string{"eth0"}, Properties: []string{"IPV6_ADDRS", "OPERATIONAL_STATE"}}
	old := map[string]delivery{}
	ctx := context.Background()
	want := ""
	step := func(s snapshot, ok bool, line string) {
		t.Helper()
		if r.apply(ctx, old, s) != ok {
			t.Fatalf("unexpected hook status at %q", line)
		}
		if line != "" {
			want += line + "\n"
		}
		data, err := os.ReadFile(path + ".out")
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want {
			t.Fatalf("events:\n%s\nwant:\n%s", data, want)
		}
	}
	link := func(id int, addr, other string) snapshot {
		return snapshot{"eth0": {index: id, values: map[string]string{"IPV6_ADDRS": addr, "OPERATIONAL_STATE": "routable", "UNWATCHED": other}}}
	}
	step(snapshot{}, true, "eth0 0 <initial> <> <>")
	step(snapshot{}, true, "")
	step(link(3, "a", ""), true, "eth0 3 <> <a> <routable>")
	step(link(3, "a", "changed"), true, "")
	step(link(3, "b", ""), true, "eth0 3 <a> <b> <routable>")
	step(link(3, "fail", ""), false, "eth0 3 <b> <fail> <routable>")
	step(link(3, "b", ""), true, "eth0 3 <b> <b> <routable>")
	step(link(3, "fail", ""), false, "eth0 3 <b> <fail> <routable>")
	step(link(3, "c", ""), true, "eth0 3 <b> <c> <routable>")
	step(link(6, "c", ""), true, "eth0 6 <c> <c> <routable>")
	step(snapshot{}, true, "eth0 0 <c> <> <>")
}

func TestLatestSnapshot(t *testing.T) {
	workers := hooks{make(chan snapshot, 1), make(chan snapshot, 1)}
	workers.publish(snapshot{"eth0": {index: 4}})
	<-workers[0]
	workers.publish(snapshot{"eth0": {index: 5}})
	for _, ch := range workers {
		if got := (<-ch)["eth0"].index; got != 5 {
			t.Errorf("stale index %d", got)
		}
	}
}
