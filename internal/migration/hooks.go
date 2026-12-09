package migration

import (
	"path/filepath"

	"github.com/samhvw8/claude-code-profile/internal/config"
)

type HookLocation int

const (
	HookLocationInside HookLocation = iota
	HookLocationOutside
	HookLocationInline
)

func (l HookLocation) String() string {
	switch l {
	case HookLocationInside:
		return "inside"
	case HookLocationOutside:
		return "outside"
	case HookLocationInline:
		return "inline"
	default:
		return "unknown"
	}
}

type ClassifiedHook struct {
	ExtractedHook
	Location     HookLocation
	RelativePath string
	ParentDirs   []string
}

type HookClassification struct {
	Inside  []ClassifiedHook
	Outside []ClassifiedHook
	Inline  []ClassifiedHook
}

func ClassifyHook(hook ExtractedHook, claudeDir string) ClassifiedHook {
	classified := ClassifiedHook{ExtractedHook: hook}
	if hook.IsInline || hook.FilePath == "" {
		classified.Location = HookLocationInline
		return classified
	}
	if hook.IsInside {
		classified.Location = HookLocationInside
		classified.RelativePath = getRelativePath(hook.FilePath, claudeDir)
	} else {
		classified.Location = HookLocationOutside
		classified.ParentDirs = getParentDirs(hook.FilePath)
	}
	return classified
}

func ClassifyHooks(hooks []ExtractedHook, claudeDir string) *HookClassification {
	result := &HookClassification{
		Inside:  make([]ClassifiedHook, 0),
		Outside: make([]ClassifiedHook, 0),
		Inline:  make([]ClassifiedHook, 0),
	}
	for _, hook := range hooks {
		c := ClassifyHook(hook, claudeDir)
		switch c.Location {
		case HookLocationInside:
			result.Inside = append(result.Inside, c)
		case HookLocationOutside:
			result.Outside = append(result.Outside, c)
		case HookLocationInline:
			result.Inline = append(result.Inline, c)
		}
	}
	return result
}

func getRelativePath(path, baseDir string) string {
	rel, err := filepath.Rel(expandHome(baseDir), expandHome(path))
	if err != nil {
		return path
	}
	return rel
}

func getParentDirs(path string) []string {
	dir := filepath.Dir(expandHome(path))
	var parents []string
	for i := 0; i < 3 && dir != "/" && dir != "." && dir != ""; i++ {
		parents = append([]string{dir}, parents...)
		dir = filepath.Dir(dir)
	}
	return parents
}

type HookMigrationChoice int

const (
	HookChoiceCopy HookMigrationChoice = iota
	HookChoiceSkip
	HookChoiceKeep
)

func (c HookMigrationChoice) String() string {
	switch c {
	case HookChoiceCopy:
		return "copy"
	case HookChoiceSkip:
		return "skip"
	case HookChoiceKeep:
		return "keep"
	default:
		return "unknown"
	}
}

type HookMigrationDecision struct {
	Hook   ClassifiedHook
	Choice HookMigrationChoice
}

type HookMigrationPlan struct {
	Inside    []ClassifiedHook
	Inline    []ClassifiedHook
	Decisions []HookMigrationDecision
}

type HookManifest struct {
	Name        string          `yaml:"name"`
	Type        config.HookType `yaml:"type"`
	Timeout     int             `yaml:"timeout,omitempty"`
	Command     string          `yaml:"command,omitempty"`
	Interpreter string          `yaml:"interpreter,omitempty"`
	Matcher     string          `yaml:"matcher,omitempty"`
	Inline      string          `yaml:"inline,omitempty"`
}

func (p *HookMigrationPlan) GetHooksToMigrate() []ClassifiedHook {
	result := append(append([]ClassifiedHook{}, p.Inside...), p.Inline...)
	for _, d := range p.Decisions {
		if d.Choice == HookChoiceCopy {
			result = append(result, d.Hook)
		}
	}
	return result
}

func (p *HookMigrationPlan) GetHooksToKeep() []ClassifiedHook {
	var result []ClassifiedHook
	for _, d := range p.Decisions {
		if d.Choice == HookChoiceKeep {
			result = append(result, d.Hook)
		}
	}
	return result
}
