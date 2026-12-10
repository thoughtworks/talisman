package helpers

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"talisman/checksumcalculator"
	"talisman/detector/severity"
	"talisman/gitrepo"
	mock "talisman/internal/mock/prompt"
	"talisman/prompt"
	"talisman/talismanrc"
	"talisman/utility"

	"github.com/golang/mock/gomock"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func TestLiteralIgnoreSuggestions(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		other    string
	}{
		{"nested brackets", "src/[something].ts", "src/s.ts"},
		{"root brackets", "[id].ts", "i.ts"},
		{"unmatched bracket", "src/unmatched[.ts", "src/unmatched.ts"},
		{"question mark", "src/file?.ts", "src/file1.ts"},
		{"asterisk", "src/file*.ts", "src/file1.ts"},
		{"backslash", `src/file\name.ts`, "src/filename.ts"},
		{"directory brackets", "src/[group]/[id].ts", "src/g/i.ts"},
		{"unicode", "src/報告[id].ts", "src/報告i.ts"},
		{"ordinary root", "plain.ts", "other.ts"},
		{"ordinary nested", "src/plain.ts", "src/other.ts"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.ContainsAny(tc.filename, "*?\\") {
				t.Skip("filename contains characters that are not portable to Windows")
			}
			inLiteralIgnoreDirectory(t)
			paths := []string{tc.filename, tc.other, "nested/" + tc.filename}
			additions := make([]gitrepo.Addition, 0, len(paths))
			for _, name := range paths {
				writeLiteralIgnoreFile(t, name, "reviewed fixture")
				additions = append(additions, gitrepo.NewAddition(name, nil))
			}
			results := NewDetectionResults()
			results.Fail(gitrepo.FilePath(tc.filename), "filecontent", "fixture", nil, severity.High)
			output := captureLiteralIgnoreOutput(t, func() {
				results.Report(prompt.NewPromptContext(false, nil), "default")
			})
			rc := parseLiteralIgnoreSuggestion(t, output)
			require.Len(t, rc.FileIgnoreConfig, 1)
			assert.True(t, results.HasFailures(), "printing a suggestion must not acknowledge a finding")
			pattern := rc.FileIgnoreConfig[0].GetFileName()
			assert.True(t, additions[0].Matches(pattern), "suggestion must match its literal filename")
			for _, other := range additions[1:] {
				assert.False(t, other.Matches(pattern), "suggestion must not match %s", other.Path)
			}
			calculator := checksumcalculator.NewChecksumCalculator(&utility.DefaultSHA256Hasher{}, additions)
			evaluator := ignoreEvaluator{calculator: calculator, talismanRC: rc}
			assert.True(t, evaluator.ShouldIgnore(additions[0], "filecontent"), "unchanged reviewed file must be ignored")
			for _, other := range additions[1:] {
				assert.False(t, evaluator.ShouldIgnore(other, "filecontent"), "other files must still be scanned")
			}
			writeLiteralIgnoreFile(t, tc.filename, "changed fixture")
			assert.False(t, evaluator.ShouldIgnore(additions[0], "filecontent"), "changed contents must invalidate the checksum")
		})
	}
}

func TestLiteralIgnoreInteractiveReporting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("interactive ignores are disabled on Windows")
	}
	for _, filename := range []string{"src/[id].ts", "[id].ts"} {
		for _, accept := range []bool{false, true} {
			name := filename + "/declined"
			if accept {
				name = filename + "/accepted"
			}
			t.Run(name, func(t *testing.T) {
				inLiteralIgnoreDirectory(t)
				require.NoError(t, exec.Command("git", "init", "--quiet").Run())
				writeLiteralIgnoreFile(t, filename, "reviewed fixture")
				writeLiteralIgnoreFile(t, "other.ts", "unreviewed fixture")
				ctrl := gomock.NewController(t)
				prompter := mock.NewMockPrompt(ctrl)
				gomock.InOrder(
					prompter.EXPECT().Confirm(gomock.Any()).Return(accept),
					prompter.EXPECT().Confirm(gomock.Any()).Return(false),
				)
				results := NewDetectionResults()
				results.Fail(gitrepo.FilePath(filename), "filecontent", "first finding", nil, severity.High)
				results.Fail(gitrepo.FilePath(filename), "filecontent", "second finding", nil, severity.High)
				results.Fail("other.ts", "filecontent", "unreviewed finding", nil, severity.High)
				captureLiteralIgnoreOutput(t, func() {
					results.Report(prompt.NewPromptContext(true, prompter), "default")
				})
				rc, err := talismanrc.Load()
				require.NoError(t, err)
				if !accept {
					assert.Empty(t, rc.FileIgnoreConfig)
					assert.Equal(t, 3, results.Summary.Types.Filecontent)
					return
				}
				require.Len(t, rc.FileIgnoreConfig, 1)
				assert.Equal(t, 1, results.Summary.Types.Filecontent, "only findings for the confirmed raw path are acknowledged")
				assert.True(t, results.HasFailures(), "unconfirmed file must keep the report failing")
				addition := gitrepo.NewAddition(filename, nil)
				calculator := checksumcalculator.NewChecksumCalculator(&utility.DefaultSHA256Hasher{}, []gitrepo.Addition{addition})
				evaluator := ignoreEvaluator{calculator: calculator, talismanRC: rc}
				assert.True(t, evaluator.ShouldIgnore(addition, "filecontent"), "persisted entry must match the confirmed file")
			})
		}
	}
}

func TestExplicitChecksumPatternsArePreserved(t *testing.T) {
	for _, pattern := range []string{"*.ts", "src/[ab].ts"} {
		t.Run(pattern, func(t *testing.T) {
			inLiteralIgnoreDirectory(t)
			additions := []gitrepo.Addition{gitrepo.NewAddition("src/a.ts", nil), gitrepo.NewAddition("src/b.ts", nil)}
			for _, addition := range additions {
				writeLiteralIgnoreFile(t, string(addition.Path), "reviewed fixture")
			}
			calculator := checksumcalculator.NewChecksumCalculator(&utility.DefaultSHA256Hasher{}, additions)
			rc := parseLiteralIgnoreSuggestion(t, calculator.SuggestTalismanRC([]string{pattern}))
			require.Len(t, rc.FileIgnoreConfig, 1)
			assert.Equal(t, pattern, rc.FileIgnoreConfig[0].GetFileName())
			evaluator := ignoreEvaluator{calculator: calculator, talismanRC: rc}
			for _, addition := range additions {
				assert.True(t, evaluator.ShouldIgnore(addition, "filecontent"))
			}
		})
	}
}

func inLiteralIgnoreDirectory(t *testing.T) {
	t.Helper()
	previous, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(t.TempDir()))
	talismanrc.SetFs__(afero.NewOsFs())
	t.Cleanup(func() {
		require.NoError(t, os.Chdir(previous))
		talismanrc.SetFs__(afero.NewOsFs())
	})
}

func writeLiteralIgnoreFile(t *testing.T, filename, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filename), 0755))
	require.NoError(t, os.WriteFile(filename, []byte(content), 0600))
}

func captureLiteralIgnoreOutput(t *testing.T, run func()) string {
	t.Helper()
	output, err := os.CreateTemp(t.TempDir(), "report")
	require.NoError(t, err)
	defer output.Close()
	previous := os.Stdout
	os.Stdout = output
	defer func() { os.Stdout = previous }()
	run()
	_, err = output.Seek(0, io.SeekStart)
	require.NoError(t, err)
	data, err := io.ReadAll(output)
	require.NoError(t, err)
	return string(data)
}

func parseLiteralIgnoreSuggestion(t *testing.T, output string) *talismanrc.TalismanRC {
	t.Helper()
	start := strings.Index(output, "fileignoreconfig:\n")
	require.NotEqual(t, -1, start, "output must contain a YAML ignore suggestion")
	var rc talismanrc.TalismanRC
	require.NoError(t, yaml.Unmarshal([]byte(output[start:]), &rc))
	return &rc
}
