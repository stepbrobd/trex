package hosts

import "strings"

// SplitTarget splits SESSION@HOST at the last @ before a possible URL
// scheme, preserving @ in labels and in ssh://user@host. An empty
// session selects the first one. Callers give exact local labels priority.
func SplitTarget(s string) (session, host string, ok bool) {
	head := s
	if before, _, ok := strings.Cut(s, "://"); ok {
		head = before
	}
	i := strings.LastIndex(head, "@")
	if i < 0 || i == len(s)-1 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// JoinTarget is session on host, as SplitTarget reads it.
func JoinTarget(session, host string) string { return session + "@" + host }
