package main

import (
	_ "embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

//go:embed hcm-version.txt
var embeddedVersion string

func buildVersion() string { return strings.TrimSpace(embeddedVersion) }

var versionPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)_hcm$`)

func parseHCMVersion(s string) ([3]uint64, error) {
	var v [3]uint64
	m := versionPattern.FindStringSubmatch(s)
	if m == nil {
		return v, fmt.Errorf("invalid HCM version")
	}
	for i := range v {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return v, err
		}
		v[i] = n
	}
	return v, nil
}

func compareHCMVersions(a, b string) (int, error) {
	x, err := parseHCMVersion(a)
	if err != nil {
		return 0, err
	}
	y, err := parseHCMVersion(b)
	if err != nil {
		return 0, err
	}
	for i := range x {
		if x[i] < y[i] {
			return -1, nil
		}
		if x[i] > y[i] {
			return 1, nil
		}
	}
	return 0, nil
}
