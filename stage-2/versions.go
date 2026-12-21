package main

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	numberText = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})$`)
	heronText  = regexp.MustCompile(`^(?:((?:0|[1-9][0-9]{0,8}))!)?((?:0|[1-9][0-9]{0,8})(?:\.(?:0|[1-9][0-9]{0,8})){0,4})(?:(a|b|rc)((?:0|[1-9][0-9]{0,8}))|\.((?:post|dev))((?:0|[1-9][0-9]{0,8})))?$`)
)

func validEcosystem(ecosystem string) bool {
	switch ecosystem {
	case "plain", "wren", "heron", "crane":
		return true
	default:
		return false
	}
}

func parseEcosystem(raw []byte, key string) (string, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return "", err
	}
	value, present := object[key]
	if !present {
		return "plain", nil
	}
	var ecosystem string
	if err := json.Unmarshal(value, &ecosystem); err != nil || !validEcosystem(ecosystem) {
		return "", errors.New("invalid ecosystem")
	}
	return ecosystem, nil
}

func parseVersion(ecosystem, text string) (Version, error) {
	if !validEcosystem(ecosystem) || len(text) == 0 || len(text) > 64 {
		return Version{}, errors.New("invalid version")
	}
	v := Version{Ecosystem: ecosystem, Text: text}
	var err error
	switch ecosystem {
	case "plain":
		v.Core, err = parseCore(text)
	case "wren":
		err = parseWren(&v, text)
	case "heron":
		err = parseHeron(&v, text)
	case "crane":
		err = parseCrane(&v, text)
	}
	if err != nil {
		return Version{}, err
	}
	return v, nil
}

func parseCore(text string) ([3]uint64, error) {
	var core [3]uint64
	parts := strings.Split(text, ".")
	if len(parts) != 3 {
		return core, errors.New("invalid plain version")
	}
	for i, part := range parts {
		n, err := parseNumber(part)
		if err != nil {
			return core, err
		}
		core[i] = n
	}
	return core, nil
}

func parseNumber(text string) (uint64, error) {
	if !numberText.MatchString(text) {
		return 0, errors.New("invalid number")
	}
	return strconv.ParseUint(text, 10, 64)
}

func parseWren(v *Version, text string) error {
	base := text
	metadata := ""
	if strings.Count(base, "+") > 1 {
		return errors.New("invalid build metadata")
	}
	if i := strings.IndexByte(base, '+'); i >= 0 {
		metadata = base[i+1:]
		base = base[:i]
		if !validIdentifiers(metadata, false) {
			return errors.New("invalid build metadata")
		}
	}
	pre := ""
	if i := strings.IndexByte(base, '-'); i >= 0 {
		pre = base[i+1:]
		base = base[:i]
		if !validIdentifiers(pre, true) {
			return errors.New("invalid pre-release")
		}
	}
	core, err := parseCore(base)
	if err != nil {
		return err
	}
	v.Core = core
	if pre == "" {
		return nil
	}
	for _, ident := range strings.Split(pre, ".") {
		item := preIdentifier{text: ident}
		if isDigits(ident) {
			n, err := parseNumber(ident)
			if err != nil {
				return err
			}
			item.numeric, item.number = true, n
		}
		v.Pre = append(v.Pre, item)
	}
	return nil
}

func validIdentifiers(text string, numericRules bool) bool {
	if text == "" {
		return false
	}
	for _, id := range strings.Split(text, ".") {
		if id == "" {
			return false
		}
		for i := 0; i < len(id); i++ {
			c := id[i]
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' ||
				c >= 'a' && c <= 'z' || c == '-') {
				return false
			}
		}
		if numericRules && isDigits(id) {
			if _, err := parseNumber(id); err != nil {
				return false
			}
		}
	}
	return true
}

func isDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range text {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

func parseHeron(v *Version, text string) error {
	m := heronText.FindStringSubmatch(text)
	if m == nil {
		return errors.New("invalid heron version")
	}
	if m[1] != "" {
		epoch, err := parseNumber(m[1])
		if err != nil {
			return err
		}
		v.Epoch = epoch
	}
	for _, part := range strings.Split(m[2], ".") {
		n, err := parseNumber(part)
		if err != nil {
			return err
		}
		v.Release = append(v.Release, n)
	}
	switch {
	case m[3] == "a":
		v.Suffix = 1
		v.SuffixNum, _ = parseNumber(m[4])
	case m[3] == "b":
		v.Suffix = 2
		v.SuffixNum, _ = parseNumber(m[4])
	case m[3] == "rc":
		v.Suffix = 3
		v.SuffixNum, _ = parseNumber(m[4])
	case m[5] == "dev":
		v.Suffix = 0
		v.SuffixNum, _ = parseNumber(m[6])
	case m[5] == "post":
		v.Suffix = 5
		v.SuffixNum, _ = parseNumber(m[6])
	default:
		v.Suffix = 4
	}
	return nil
}

func parseCrane(v *Version, text string) error {
	base := text
	if strings.Count(base, ":") > 1 {
		return errors.New("invalid crane epoch")
	}
	if i := strings.IndexByte(base, ':'); i >= 0 {
		epoch, err := parseNumber(base[:i])
		if err != nil {
			return err
		}
		v.Epoch = epoch
		base = base[i+1:]
	}
	if strings.Count(base, "-") > 1 {
		return errors.New("invalid crane revision")
	}
	v.Upstream, v.Revision = base, "0"
	if i := strings.IndexByte(base, '-'); i >= 0 {
		v.Upstream, v.Revision = base[:i], base[i+1:]
	}
	if v.Upstream == "" || v.Upstream[0] < '0' || v.Upstream[0] > '9' || v.Revision == "" {
		return errors.New("invalid crane version")
	}
	if err := validateCranePart(v.Upstream); err != nil {
		return err
	}
	return validateCranePart(v.Revision)
}

func validateCranePart(part string) error {
	digitRun := 0
	for i := 0; i < len(part); i++ {
		c := part[i]
		if c >= '0' && c <= '9' {
			digitRun++
			if digitRun > 9 {
				return errors.New("crane digit run is too long")
			}
			continue
		}
		digitRun = 0
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' ||
			c == '.' || c == '+' || c == '~') {
			return errors.New("invalid crane character")
		}
	}
	return nil
}

func versionText(v Version) string { return v.Text }

func versionLess(a, b Version) bool { return compareVersion(a, b) < 0 }

func sameVersion(a, b Version) bool { return compareVersion(a, b) == 0 }

func compareVersion(a, b Version) int {
	if a.Ecosystem != b.Ecosystem {
		return compareString(a.Ecosystem, b.Ecosystem)
	}
	switch a.Ecosystem {
	case "plain":
		return compareNumbers(a.Core[:], b.Core[:])
	case "wren":
		if cmp := compareNumbers(a.Core[:], b.Core[:]); cmp != 0 {
			return cmp
		}
		if len(a.Pre) == 0 || len(b.Pre) == 0 {
			switch {
			case len(a.Pre) == 0 && len(b.Pre) != 0:
				return 1
			case len(a.Pre) != 0 && len(b.Pre) == 0:
				return -1
			default:
				return 0
			}
		}
		for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
			x, y := a.Pre[i], b.Pre[i]
			if x.numeric && y.numeric {
				if cmp := compareUint(x.number, y.number); cmp != 0 {
					return cmp
				}
			} else if x.numeric != y.numeric {
				if x.numeric {
					return 1
				}
				return -1
			} else if cmp := compareString(x.text, y.text); cmp != 0 {
				return cmp
			}
		}
		return compareInt(len(a.Pre), len(b.Pre))
	case "heron":
		if cmp := compareUint(a.Epoch, b.Epoch); cmp != 0 {
			return cmp
		}
		if cmp := comparePadded(a.Release, b.Release); cmp != 0 {
			return cmp
		}
		if cmp := compareInt(a.Suffix, b.Suffix); cmp != 0 {
			return cmp
		}
		return compareUint(a.SuffixNum, b.SuffixNum)
	case "crane":
		if cmp := compareUint(a.Epoch, b.Epoch); cmp != 0 {
			return cmp
		}
		if cmp := compareCranePart(a.Upstream, b.Upstream); cmp != 0 {
			return cmp
		}
		return compareCranePart(a.Revision, b.Revision)
	default:
		return 0
	}
}

func compareNumbers(a, b []uint64) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if cmp := compareUint(a[i], b[i]); cmp != 0 {
			return cmp
		}
	}
	return compareInt(len(a), len(b))
}

func comparePadded(a, b []uint64) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := uint64(0), uint64(0)
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if cmp := compareUint(x, y); cmp != 0 {
			return cmp
		}
	}
	return 0
}

func compareCranePart(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
			x, y := byte(0), byte(0)
			if i < len(a) && !isDigit(a[i]) {
				x = a[i]
				i++
			}
			if j < len(b) && !isDigit(b[j]) {
				y = b[j]
				j++
			}
			if cmp := compareCraneChar(x, y); cmp != 0 {
				return cmp
			}
		}
		startI, startJ := i, j
		for i < len(a) && isDigit(a[i]) {
			i++
		}
		for j < len(b) && isDigit(b[j]) {
			j++
		}
		x, y := stripZeros(a[startI:i]), stripZeros(b[startJ:j])
		if len(x) != len(y) {
			return compareInt(len(x), len(y))
		}
		if cmp := compareString(x, y); cmp != 0 {
			return cmp
		}
	}
	return 0
}

func compareCraneChar(a, b byte) int {
	rank := func(c byte) int {
		switch {
		case c == '~':
			return -1
		case c == 0:
			return 0
		case c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z':
			return int(c) + 1
		case c == '.':
			return 1000
		case c == '+':
			return 1001
		default:
			return int(c) + 1
		}
	}
	return compareInt(rank(a), rank(b))
}

func stripZeros(text string) string {
	i := 0
	for i < len(text) && text[i] == '0' {
		i++
	}
	return text[i:]
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func compareUint(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareString(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
