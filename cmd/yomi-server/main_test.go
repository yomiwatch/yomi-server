package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseServerArgs(t *testing.T) {
	for _, c := range []struct {
		args      []string
		check, ok bool
	}{
		{nil, false, true},
		{[]string{"--healthcheck"}, true, true},
		{[]string{"-healthcheck"}, true, true},
		{[]string{"updte"}, false, false},
		{[]string{"--healthcheck", "extra"}, false, false},
		{[]string{"--nope"}, false, false},
	} {
		var stderr bytes.Buffer
		check, ok := parseServerArgs(c.args, &stderr)
		if check != c.check || ok != c.ok {
			t.Errorf("%q: check %v ok %v, want %v %v", c.args, check, ok, c.check, c.ok)
		}
		if !c.ok && !strings.Contains(stderr.String(), "Usage") {
			t.Errorf("%q: stderr %q, want the usage", c.args, stderr.String())
		}
		if c.ok && stderr.Len() != 0 {
			t.Errorf("%q: stderr %q, want nothing", c.args, stderr.String())
		}
	}
}
