package main

import (
	"testing"

	"maragu.dev/is"
)

func TestHashPort(t *testing.T) {
	// The expected ports come from the shell, with printf '%s' "$dir/$name" | cksum | awk '{ print 20000 + $1 % 10000 }'.
	tests := []struct {
		dir      string
		name     string
		expected int
	}{
		{dir: "/home/me/app", name: "app", expected: 21334},
		{dir: "/home/me/app", name: "web", expected: 23678},
		{dir: "/home/me/app", name: "worker", expected: 22114},
		{dir: "/home/me/app/.claude/worktrees/feature", name: "app", expected: 22339},
		{dir: "/home/me/app/.claude/worktrees/feature", name: "web", expected: 25355},
		{dir: "/home/me/app/.claude/worktrees/feature", name: "worker", expected: 21410},
	}

	for _, test := range tests {
		t.Run("should return the same port as cksum in the shell for "+test.dir+"/"+test.name, func(t *testing.T) {
			is.Equal(t, test.expected, hashPort(test.dir, test.name))
		})
	}
}
