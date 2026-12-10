package gitrepo

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExplicitRootFilePatterns(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{`./\[id\].ts`, "[id].ts", true},
		{`./\[id\].ts`, "nested/[id].ts", false},
		{"./plain.ts", "plain.ts", true},
		{"./plain.ts", "nested/plain.ts", false},
		{"./*.ts", "plain.ts", true},
		{"./*.ts", "nested/plain.ts", false},
		{`./src/\[id\].ts`, "src/[id].ts", true},
		{`\[id\].ts`, "nested/[id].ts", true},
		{"*.ts", "nested/plain.ts", true},
		{"plain.ts", "nested/plain.ts", false},
		{"src/", "src/nested/plain.ts", true},
	}
	for _, tc := range cases {
		t.Run(tc.pattern+"/"+tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, NewAddition(tc.path, nil).Matches(tc.pattern))
		})
	}
}
