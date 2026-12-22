package http

import (
	"testing"

	"maragu.dev/is"
)

func TestLocalPath(t *testing.T) {
	tests := []struct {
		name, input, expected string
	}{
		{name: "a path with a query", input: "/a/b?c=d", expected: "/a/b?c=d"},
		{name: "the root", input: "/", expected: "/"},
		{name: "an escaped URL in a path", input: "/at%3A%2F%2Fdid%3Aplc%3Aabc", expected: "/at%3A%2F%2Fdid%3Aplc%3Aabc"},
		{name: "a URL in a query", input: "/a?b=https://example.com", expected: "/a?b=https://example.com"},
		{name: "nothing", input: "", expected: "/"},
		{name: "a relative path", input: "a/b", expected: "/"},
		{name: "a host without a scheme", input: "//evil.example", expected: "/"},
		{name: "a host with more slashes", input: "///evil.example", expected: "/"},
		{name: "a backslash for a slash", input: `/\evil.example`, expected: "/"},
		{name: "two backslashes", input: `\\evil.example`, expected: "/"},
		{name: "a backslash further on", input: `/a/..\\evil.example`, expected: "/"},
		{name: "a tab that browsers drop", input: "/\t/evil.example", expected: "/"},
		{name: "a newline that browsers drop", input: "/\n/evil.example", expected: "/"},
		{name: "a leading space", input: " //evil.example", expected: "/"},
		{name: "a URL", input: "https://evil.example", expected: "/"},
		{name: "a URL without slashes", input: "https:evil.example", expected: "/"},
		{name: "a script", input: "javascript:alert(1)", expected: "/"},
		{name: "a broken escape", input: "/%zz", expected: "/"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			is.Equal(t, test.expected, localPath(test.input))
		})
	}
}
