package freshsmoke

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchGoVersionParsesGoDevJSON(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not available")
	}

	largePrettyJSON := buildLargePrettyGoDevJSON("go1.27.5", "go1.26.9", 400)

	cases := []struct {
		name           string
		goMod          string
		downloadJSON   string
		downloadFailed bool
		want           string
	}{
		{
			name:  "pretty-printed json with spaces after colon",
			goMod: "module example.com/test\n\ngo 1.26.5\n\ntoolchain go1.27.5\n",
			downloadJSON: "[\n" +
				" {\n" +
				"  \"version\": \"go1.27.5\",\n" +
				"  \"stable\": true,\n" +
				"  \"files\": [\n" +
				"   {\n" +
				"    \"filename\": \"go1.27.5.src.tar.gz\",\n" +
				"    \"version\": \"go1.27.5\"\n" +
				"   }\n" +
				"  ]\n" +
				" },\n" +
				" {\n" +
				"  \"version\": \"go1.26.9\",\n" +
				"  \"stable\": true\n" +
				" }\n" +
				"]\n",
			want: "go1.27.5",
		},
		{
			name:         "large pretty-printed json does not trigger pipefail",
			goMod:        "module example.com/test\n\ngo 1.26.5\n\ntoolchain go1.27.5\n",
			downloadJSON: largePrettyJSON,
			want:         "go1.27.5",
		},
		{
			name:         "compact single-line json picks first version",
			goMod:        "module example.com/test\n\ngo 1.26.5\n",
			downloadJSON: `[{"version":"go1.27.5","stable":true},{"version":"go1.26.9","stable":true}]`,
			want:         "go1.27.5",
		},
		{
			name:         "whitespace before and after colon",
			goMod:        "module example.com/test\n\ngo 1.26.5\n",
			downloadJSON: "{\n  \"version\" :\t \"go1.28.1\"\n}\n",
			want:         "go1.28.1",
		},
		{
			name:         "unparseable json falls back to go.mod toolchain",
			goMod:        "module example.com/test\n\ngo 1.26.5\n\ntoolchain go1.27.5\n",
			downloadJSON: "[]\n",
			want:         "go1.27.5",
		},
		{
			name:           "download failure falls back to go.mod toolchain",
			goMod:          "module example.com/test\n\ngo 1.26.5\n\ntoolchain go1.27.5\n",
			downloadFailed: true,
			want:           "go1.27.5",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				fakeDotfiles := newFakeDotfilesRoot(t, testCase.goMod)
				extraEnv := []string{
					"DOTDOTFILES=" + fakeDotfiles,
					"GO_BOOTSTRAP_VERSION=",
				}
				if testCase.downloadFailed {
					extraEnv = append(extraEnv, "BOOTSTRAP_TEST_DOWNLOAD_STATUS=fail")
				} else {
					fixturePath := filepath.Join(t.TempDir(), "versions.json")
					if err := os.WriteFile(
						fixturePath,
						[]byte(testCase.downloadJSON),
						0o600,
					); err != nil {
						t.Fatalf("writing download fixture: %v", err)
					}

					extraEnv = append(extraEnv, "BOOTSTRAP_TEST_DOWNLOAD_FIXTURE="+fixturePath)
				}

				got := runBootstrapFunc(t, extraEnv, "fetch_go_version")
				if got != testCase.want {
					t.Fatalf("fetch_go_version() = %q, want %q", got, testCase.want)
				}
			},
		)
	}
}

func TestRequiredGoVersionReadsGoAndToolchainDirectives(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not available")
	}

	cases := []struct {
		name  string
		goMod string
		want  string
	}{
		{
			name:  "prefers newer toolchain over go directive",
			goMod: "module example.com/test\n\ngo 1.26.5\n\ntoolchain go1.27.5\n",
			want:  "1.27.5",
		},
		{
			name:  "uses go directive when toolchain is absent",
			goMod: "module example.com/test\n\ngo 1.26.5\n",
			want:  "1.26.5",
		},
		{
			name:  "ignores non-numeric toolchain directives",
			goMod: "module example.com/test\n\ngo 1.26.5\n\ntoolchain default\n",
			want:  "1.26.5",
		},
		{
			name:  "prefers go directive when newer than toolchain",
			goMod: "module example.com/test\n\ngo 1.27.5\n\ntoolchain go1.27.4\n",
			want:  "1.27.5",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				fakeDotfiles := newFakeDotfilesRoot(t, testCase.goMod)
				got := runBootstrapFunc(
					t,
					[]string{"DOTDOTFILES=" + fakeDotfiles},
					"required_go_version",
				)
				if got != testCase.want {
					t.Fatalf("required_go_version() = %q, want %q", got, testCase.want)
				}
			},
		)
	}
}

func buildLargePrettyGoDevJSON(firstVersion string, secondVersion string, repeatFiles int) string {
	var builder strings.Builder
	builder.WriteString("[\n {\n  \"version\": \"")
	builder.WriteString(firstVersion)
	builder.WriteString("\",\n  \"stable\": true,\n  \"files\": [\n")

	for index := range repeatFiles {
		builder.WriteString("   {\n    \"filename\": \"")
		builder.WriteString(firstVersion)
		builder.WriteString(".tar.gz\",\n    \"version\": \"")
		builder.WriteString(firstVersion)
		builder.WriteString("\"\n   }")
		if index+1 < repeatFiles {
			builder.WriteString(",")
		}

		builder.WriteString("\n")
	}

	builder.WriteString("  ]\n },\n {\n  \"version\": \"")
	builder.WriteString(secondVersion)
	builder.WriteString("\",\n  \"stable\": true\n }\n]\n")

	return builder.String()
}

func newFakeDotfilesRoot(t *testing.T, goModContent string) string {
	t.Helper()

	root := t.TempDir()
	dotsDir := filepath.Join(root, "dots")
	if err := os.MkdirAll(dotsDir, 0o755); err != nil {
		t.Fatalf("creating fake dots directory: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(dotsDir, "go.mod"),
		[]byte(goModContent),
		0o600,
	); err != nil {
		t.Fatalf("writing fake go.mod: %v", err)
	}

	return root
}

func runBootstrapFunc(t *testing.T, extraEnv []string, funcName string, args ...string) string {
	t.Helper()

	workingDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getting working directory: %v", err)
	}

	bootstrapScript := filepath.Join(workingDir, "..", "..", "bootstrap-go.sh")
	helperScript := filepath.Join(workingDir, "testdata", "run_bootstrap_func.sh")

	commandArgs := make([]string, 0, 3+len(args))
	commandArgs = append(commandArgs, helperScript, bootstrapScript, funcName)
	commandArgs = append(commandArgs, args...)

	command := exec.Command("bash", commandArgs...)
	command.Env = append(os.Environ(), extraEnv...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("running %s: %v\n%s", funcName, err, output)
	}

	return strings.TrimSpace(string(output))
}
