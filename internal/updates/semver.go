package updates

import (
	"fmt"
	"strconv"
	"strings"
)

type semver struct {
	major, minor, patch int
	pre                 []string
}

func parseSemver(s string) (semver, error) {
	orig := s
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("invalid version %q", orig)
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || (len(p) > 1 && p[0] == '0') || p[0] == '+' {
			return semver{}, fmt.Errorf("invalid version %q", orig)
		}
		n[i] = v
	}
	v := semver{major: n[0], minor: n[1], patch: n[2]}
	if hasPre {
		if pre == "" {
			return semver{}, fmt.Errorf("invalid version %q", orig)
		}
		v.pre = strings.Split(pre, ".")
		for _, id := range v.pre {
			if id == "" {
				return semver{}, fmt.Errorf("invalid version %q", orig)
			}
		}
	}
	return v, nil
}

func isNumeric(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Compare orders two versions by semver 2.0 precedence on
// MAJOR.MINOR.PATCH[-pre]. A leading "v" is accepted and build metadata is
// ignored. It returns -1, 0 or 1.
func Compare(a, b string) (int, error) {
	x, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	y, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	for _, c := range []int{cmpInt(x.major, y.major), cmpInt(x.minor, y.minor), cmpInt(x.patch, y.patch)} {
		if c != 0 {
			return c, nil
		}
	}
	switch {
	case len(x.pre) == 0 && len(y.pre) == 0:
		return 0, nil
	case len(x.pre) == 0:
		return 1, nil
	case len(y.pre) == 0:
		return -1, nil
	}
	for i := 0; i < len(x.pre) && i < len(y.pre); i++ {
		p, q := x.pre[i], y.pre[i]
		pn, qn := isNumeric(p), isNumeric(q)
		switch {
		case pn && qn:
			pi, _ := strconv.ParseUint(p, 10, 64)
			qi, _ := strconv.ParseUint(q, 10, 64)
			if pi != qi {
				if pi < qi {
					return -1, nil
				}
				return 1, nil
			}
		case pn:
			return -1, nil
		case qn:
			return 1, nil
		default:
			if c := strings.Compare(p, q); c != 0 {
				return c, nil
			}
		}
	}
	return cmpInt(len(x.pre), len(y.pre)), nil
}
