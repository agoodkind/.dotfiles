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

func TestFailedBuildUsesSavedProgramOnlyForGitHooks(t *testing.T) {
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	const warning = "The Git hook is using the last working build."

	for _, testCase := range []struct {
		name        string
		command     string
		savedStatus string
		wantStatus  int
		wantSaved   bool
	}{
		{"hook succeeds", "git-hook", "0", 0, true},
		{"hook refuses", "git-hook", "3", 3, true},
		{"sync fails", "sync", "0", 1, false},
	} {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				binaryDir := t.TempDir()
				if err := os.Symlink(
					filepath.Join(testdata, "saved-dots.sh"),
					filepath.Join(binaryDir, "dots"),
				); err != nil {
					t.Fatal(err)
				}

				command := bootstrapCommand(
					t,
					[]string{
						"DOTDOTFILES=" + newFakeDotfilesRoot(
							t,
							"module example.com/test\n\ngo 1.27.5\n",
						),
						"GO_BINARY=" + filepath.Join(testdata, "failing-go.sh"),
						"DOTS_BINARY_DIR=" + binaryDir,
						"DOTS_BINARY=" + filepath.Join(binaryDir, "dots"),
						"DOTS_BUILD_HASH_FILE=" + filepath.Join(binaryDir, "hash"),
						"DOTS_BUILD_LOCK_FILE=" + filepath.Join(binaryDir, "lock"),
						"DOTS_SYNC_REVISION=",
						"SAVED_DOTS_STATUS=" + testCase.savedStatus,
					},
					"run_dots_go_command",
					testCase.command,
					"reference-transaction",
					"prepared",
				)
				output, _ := command.CombinedOutput()
				if status := command.ProcessState.ExitCode(); status != testCase.wantStatus {
					t.Fatalf("exit status = %d, want %d:\n%s", status, testCase.wantStatus, output)
				}

				savedCall := "saved dots: " + testCase.command + " reference-transaction prepared"
				for _, text := range []string{warning, savedCall} {
					if strings.Contains(string(output), text) != testCase.wantSaved {
						t.Fatalf(
							"output has %q = %t, want %t:\n%s",
							text,
							!testCase.wantSaved,
							testCase.wantSaved,
							output,
						)
					}
				}
			},
		)
	}
}

// TestCurrentProgramRunsWithoutGo checks that a command starts Go only after a
// change in the dots folder.
func TestCurrentProgramRunsWithoutGo(t *testing.T) {
	testdata, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}

	root := newFakeDotfilesRoot(t, "module example.com/test\n\ngo 1.27.5\n")
	source := filepath.Join(root, "dots", "main.go")
	binaryDir := t.TempDir()
	recorded := filepath.Join(t.TempDir(), "commands")

	writeSource := func(content string) {
		t.Helper()

		if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// run returns the Go commands that one Git hook started.
	run := func() string {
		t.Helper()

		if err := os.WriteFile(recorded, nil, 0o600); err != nil {
			t.Fatal(err)
		}

		output := runBootstrapFunc(
			t,
			[]string{
				"DOTDOTFILES=" + root,
				"GO_BINARY=" + filepath.Join(testdata, "recording-go.sh"),
				"RECORDED_GO_COMMANDS=" + recorded,
				"SAVED_DOTS_PROGRAM=" + filepath.Join(testdata, "saved-dots.sh"),
				"SAVED_DOTS_STATUS=0",
				"DOTS_BINARY_DIR=" + binaryDir,
				"DOTS_BINARY=" + filepath.Join(binaryDir, "dots"),
				"DOTS_BUILD_HASH_FILE=" + filepath.Join(binaryDir, "hash"),
				"DOTS_BUILD_LOCK_FILE=" + filepath.Join(binaryDir, "lock"),
				"DOTS_CHECKED_FILE=" + filepath.Join(binaryDir, "checked"),
			},
			"run_dots_go_command",
			"git-hook",
			"prepared",
		)
		if !strings.Contains(output, "saved dots: git-hook prepared") {
			t.Fatalf("the hook did not run dots:\n%s", output)
		}

		commands, err := os.ReadFile(recorded)
		if err != nil {
			t.Fatal(err)
		}

		return string(commands)
	}

	writeSource("first")

	if commands := run(); !strings.Contains(commands, "build") {
		t.Fatalf("the first run did not build: %q", commands)
	}

	// This run compares every file, and records the result.
	run()

	if commands := run(); commands != "" {
		t.Fatalf("a run without a change started Go: %q", commands)
	}

	// The new content has the old size and the old modification time.
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}

	writeSource("other")

	if err := os.Chtimes(source, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}

	if commands := run(); !strings.Contains(commands, "build") {
		t.Fatalf("a changed source did not build: %q", commands)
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

	output, err := bootstrapCommand(t, extraEnv, funcName, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("running %s: %v\n%s", funcName, err, output)
	}

	return strings.TrimSpace(string(output))
}

func bootstrapCommand(
	t *testing.T,
	extraEnv []string,
	funcName string,
	args ...string,
) *exec.Cmd {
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

	return command
}
