package facts

import "strings"

// FormatUnsafeForTextf reports whether format string s contains %T, %p, or
// dynamic '*' width/precision specifiers that change behavior or fail when a
// reactive pointer (*ui.Signal[T], etc.) is passed directly to ui.Textf.
func FormatUnsafeForTextf(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		i++
		if i >= len(s) {
			return false
		}
		if s[i] == '%' {
			continue
		}
		// Skip flags.
		for i < len(s) && strings.IndexByte("+-# 0", s[i]) >= 0 {
			i++
		}
		// Optional argument index [n] before width.
		if i < len(s) && s[i] == '[' {
			for i < len(s) && s[i] != ']' {
				i++
			}
			if i < len(s) {
				i++
			}
		}
		// Width: digits or '*'.
		if i < len(s) && s[i] == '*' {
			return true
		}
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		// Optional precision: '.' followed by optional [n] and digits or '*'.
		if i < len(s) && s[i] == '.' {
			i++
			if i < len(s) && s[i] == '[' {
				for i < len(s) && s[i] != ']' {
					i++
				}
				if i < len(s) {
					i++
				}
			}
			if i < len(s) && s[i] == '*' {
				return true
			}
			for i < len(s) && s[i] >= '0' && s[i] <= '9' {
				i++
			}
		}
		// Optional argument index [n] before verb.
		if i < len(s) && s[i] == '[' {
			for i < len(s) && s[i] != ']' {
				i++
			}
			if i < len(s) {
				i++
			}
		}
		if i >= len(s) {
			return false
		}
		if s[i] == 'T' || s[i] == 'p' {
			return true
		}
	}
	return false
}
