package compilation

import (
	"path/filepath"
	"testing"
)

func writeTestRule(t *testing.T, rulesDir string, name string, meta string, body string) {
	t.Helper()
	writeTestFile(t, filepath.Join(rulesDir, name, "meta.yaml"), meta)
	writeTestFile(t, filepath.Join(rulesDir, name, "RULE.md"), body)
}

func writeTestSkill(
	t *testing.T,
	skillsDir string,
	name string,
	description string,
	body string,
) {
	t.Helper()
	writeTestFile(
		t,
		filepath.Join(skillsDir, name, "meta.yaml"),
		"name: "+name+"\ndescription: "+description+"\n",
	)
	writeTestFile(t, filepath.Join(skillsDir, name, "SKILL.md"), body)
}
