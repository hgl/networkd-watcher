package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type rule struct {
	path       string
	Interfaces []string `json:"interfaces"`
	Properties []string `json:"properties"`
}

// Accept the "watch" spelling used in early hand-written rule files.
func readRule(path string) (rule, error) {
	var config struct {
		rule
		Watch []string `json:"watch"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rule{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&config); err != nil {
		return rule{}, err
	}
	if dec.Decode(new(any)) != io.EOF {
		return rule{}, errors.New("unexpected trailing JSON")
	}
	r := config.rule
	if len(config.Watch) > 0 {
		if len(r.Properties) > 0 {
			return rule{}, errors.New("use only one of properties and watch")
		}
		r.Properties = config.Watch
	}
	if len(r.Interfaces) == 0 || len(r.Properties) == 0 {
		return rule{}, errors.New("interfaces and properties must both be non-empty")
	}
	known, _ := (link{}).properties()
	for _, key := range r.Properties {
		if _, ok := known[key]; !ok {
			return rule{}, fmt.Errorf("unknown property %q", key)
		}
	}
	for _, name := range r.Interfaces {
		if name == "" || name == "." || name == ".." || len(name) > 15 || strings.ContainsAny(name, "/:\x00\t\n ") {
			return rule{}, fmt.Errorf("invalid interface name %q", name)
		}
	}
	slices.Sort(r.Properties)
	r.Properties = slices.Compact(r.Properties)
	slices.Sort(r.Interfaces)
	r.Interfaces = slices.Compact(r.Interfaces)
	r.path = strings.TrimSuffix(path, ".json")
	info, err := os.Stat(r.path)
	if err != nil {
		return rule{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return rule{}, fmt.Errorf("%q must be executable", r.path)
	}
	return r, nil
}

func loadRules(dir string) ([]rule, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var rules []rule
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, file.Name())
		r, err := readRule(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		rules = append(rules, r)
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("%s: no JSON rules found", dir)
	}
	return rules, nil
}
