package compilation

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func RenderRuleFiles(
	src string,
	dst string,
	ext string,
	format RuleTargetFormat,
	style RuleRenderStyle,
) error {
	sourceSet, err := loadRuleSourceSetForTest(src)
	if err != nil {
		return err
	}

	_, err = RenderRuleFilesFromSourceSet(sourceSet, dst, ext, format, style)

	return err
}

func RenderRulesAsInstructionDoc(
	src string,
	dst string,
	title string,
	style RuleRenderStyle,
) error {
	sourceSet, err := loadRuleSourceSetForTest(src)
	if err != nil {
		return err
	}

	_, err = RenderRulesAsInstructionDocFromSourceSet(sourceSet, dst, title, style)

	return err
}

func RenderCopilotInstructionFiles(src string, dst string, style RuleRenderStyle) error {
	sourceSet, err := loadRuleSourceSetForTest(src)
	if err != nil {
		return err
	}

	_, err = RenderCopilotInstructionFilesFromSourceSet(sourceSet, dst, style)

	return err
}

func RenderRulesForUpload(src string, style RuleRenderStyle) ([]RenderedRule, error) {
	sourceSet, err := loadRuleSourceSetForTest(src)
	if err != nil {
		return nil, err
	}

	return RenderRulesForUploadFromSourceSet(sourceSet, style)
}

func RenderSkillDirs(src string, dst string, style SkillRefStyle) error {
	sourceSet, err := loadRuleSourceSetForTest(filepath.Join(filepath.Dir(src), "rules"))
	if err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("reading skills directory %s: %w", src, err)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		skill, err := loadSkillSourceForTest(filepath.Join(src, entry.Name()), entry.Name())
		if err != nil {
			return err
		}

		sourceSet.Skills[entry.Name()] = skill
	}

	_, err = RenderSkillDirsFromSourceSet(sourceSet, dst, style)

	return err
}

func loadRuleSourceSetForTest(rulesDir string) (CorpusSourceSet, error) {
	sourceSet := CorpusSourceSet{
		Rules:  make(map[string]RuleSource),
		Skills: make(map[string]SkillSource),
		Agents: make(map[string]AgentSource),
	}
	entries, err := os.ReadDir(rulesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return sourceSet, nil
		}

		return sourceSet, fmt.Errorf("reading test rules: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			rule, err := loadRuleDirForTest(filepath.Join(rulesDir, entry.Name()), entry.Name())
			if err != nil {
				return sourceSet, err
			}

			sourceSet.Rules[entry.Name()] = rule

			continue
		}

		if filepath.Ext(entry.Name()) != ".mdc" {
			continue
		}

		content, err := os.ReadFile(filepath.Clean(filepath.Join(rulesDir, entry.Name())))
		if err != nil {
			return sourceSet, fmt.Errorf("reading test rule %s: %w", entry.Name(), err)
		}

		rule, err := ParseRuleSource(string(content))
		if err != nil {
			return sourceSet, fmt.Errorf("parsing test rule %s: %w", entry.Name(), err)
		}

		name := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		sourceSet.Rules[name] = rule
	}

	return sourceSet, nil
}

func loadRuleDirForTest(ruleDir string, name string) (RuleSource, error) {
	metaYAML, err := os.ReadFile(filepath.Clean(filepath.Join(ruleDir, "meta.yaml")))
	if err != nil {
		return RuleSource{}, fmt.Errorf("reading test rule metadata %s: %w", name, err)
	}

	body, err := os.ReadFile(filepath.Clean(filepath.Join(ruleDir, "RULE.md")))
	if err != nil {
		return RuleSource{}, fmt.Errorf("reading test rule body %s: %w", name, err)
	}

	rule, err := ParseRuleMetadata(string(metaYAML), string(body))
	if err != nil {
		return RuleSource{}, fmt.Errorf("parsing test rule %s: %w", name, err)
	}

	return rule, nil
}

func loadSkillSourceForTest(skillDir string, name string) (SkillSource, error) {
	metaPath := filepath.Join(skillDir, "meta.yaml")
	if _, err := os.Stat(metaPath); err == nil {
		return loadSkillSidecarForTest(skillDir, name)
	}

	files := make(map[string]string)
	if err := readSkillFilesForTest(skillDir, "", files); err != nil {
		return SkillSource{}, err
	}

	content, ok := files["SKILL.md"]
	if !ok {
		content, ok = files["SKILL.md.tmpl"]
		if ok {
			delete(files, "SKILL.md.tmpl")
			files["SKILL.md"] = content
		}
	}

	if !ok {
		return SkillSource{}, fmt.Errorf("test skill %s has no SKILL.md source", name)
	}

	meta, body, err := parseSkillDocument(content)
	if err != nil {
		return SkillSource{}, fmt.Errorf("parsing test skill %s: %w", name, err)
	}

	files["SKILL.md"] = body

	description := strings.TrimSpace(meta.Description)
	if description == "" {
		description = name
	}

	skillName := strings.TrimSpace(meta.Name)
	if skillName == "" {
		skillName = name
	}

	return SkillSource{Name: skillName, Description: description, Files: files}, nil
}

func loadSkillSidecarForTest(skillDir string, name string) (SkillSource, error) {
	metaYAML, err := os.ReadFile(filepath.Clean(filepath.Join(skillDir, "meta.yaml")))
	if err != nil {
		return SkillSource{}, fmt.Errorf("reading test skill metadata %s: %w", name, err)
	}

	meta, err := ParseSkillMetadata(string(metaYAML))
	if err != nil {
		return SkillSource{}, fmt.Errorf("parsing test skill metadata %s: %w", name, err)
	}

	files := make(map[string]string)
	if err := readSkillFilesForTest(skillDir, "", files); err != nil {
		return SkillSource{}, err
	}

	delete(files, "meta.yaml")

	return SkillSource{Name: meta.Name, Description: meta.Description, Files: files}, nil
}

func readSkillFilesForTest(root string, relativeDir string, files map[string]string) error {
	current := filepath.Join(root, relativeDir)
	entries, err := os.ReadDir(current)
	if err != nil {
		return fmt.Errorf("reading test skill directory %s: %w", current, err)
	}

	for _, entry := range entries {
		relativePath := filepath.Join(relativeDir, entry.Name())
		if entry.IsDir() {
			if err := readSkillFilesForTest(root, relativePath, files); err != nil {
				return err
			}

			continue
		}

		content, err := os.ReadFile(filepath.Clean(filepath.Join(root, relativePath)))
		if err != nil {
			return fmt.Errorf("reading test skill file %s: %w", relativePath, err)
		}

		files[filepath.ToSlash(relativePath)] = string(content)
	}

	return nil
}
